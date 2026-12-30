package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"strings"
	"sync"
	"time"

	"hostshare/internal/auth"
	"hostshare/internal/media"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
	"hostshare/internal/transport"
	"hostshare/internal/tunnel"
)

// HostControllerConfig configures the managed external Client Transport listener.
type HostControllerConfig struct {
	ListenAddr        string
	Domain            string
	DataDir           string
	HeartbeatInterval time.Duration
	TrustedProxies    *tunnel.TrustedProxies
	TransportConfig   *transport.Config
	WebFS             fs.FS
	Limiter           *TransferLimiter
	Auth              *auth.Service
	Media             *media.Service
	OnStateChange     func(online bool)
}

// HostController manages dynamic Go Offline / Come Online toggling and pluggable Transport switching
// for the external Client Server while keeping the localhost-only Admin Server isolated.
type HostController struct {
	cfg          HostControllerConfig
	store        *store.Store
	thumbs       *thumbs.Service
	media        *media.Service
	auth         *auth.Service
	auditDeduper *TransferAuditDeduper

	mu              sync.Mutex
	domain          string
	online          bool
	boundAddr       string
	transportCfg    transport.Config
	trustedProxies  *tunnel.TrustedProxies
	activeTransport transport.Transport
	server          *Server
	serveDone       chan error
	onChange        func(online bool)
}

// NewHostController constructs a controller ready to bring the Client listener online.
func NewHostController(cfg HostControllerConfig, st *store.Store, thumbSvc *thumbs.Service) *HostController {
	if cfg.Limiter == nil {
		cfg.Limiter = NewTransferLimiter(0, 0)
	}
	trCfg := transport.Config{
		Mode:           transport.ModeDirect,
		BindAddr:       cfg.ListenAddr,
		TrustedProxies: []string{"127.0.0.1/32"},
		TSNetHostname:  transport.SanitizeTSNetHostname(cfg.Domain),
		TSNetStateDir:  ".hostshare-tsnet",
	}
	if cfg.TransportConfig != nil {
		trCfg = *cfg.TransportConfig
		if trCfg.Mode == "" {
			trCfg.Mode = transport.ModeDirect
		}
		if trCfg.BindAddr == "" {
			trCfg.BindAddr = cfg.ListenAddr
		}
		if trCfg.TSNetHostname == "" {
			trCfg.TSNetHostname = transport.SanitizeTSNetHostname(cfg.Domain)
		}
		if trCfg.TSNetStateDir == "" {
			trCfg.TSNetStateDir = ".hostshare-tsnet"
		}
	}

	trusted := cfg.TrustedProxies
	if trusted == nil && len(trCfg.TrustedProxies) > 0 {
		if parsed, err := tunnel.ParseTrustedProxies(trCfg.TrustedProxies); err == nil {
			trusted = parsed
		}
	}

	return &HostController{
		cfg:            cfg,
		store:          st,
		thumbs:         thumbSvc,
		media:          cfg.Media,
		auth:           cfg.Auth,
		auditDeduper:   NewTransferAuditDeduper(0, nil),
		domain:         cfg.Domain,
		transportCfg:   trCfg,
		trustedProxies: trusted,
		onChange:       cfg.OnStateChange,
	}
}

// SetOnStateChange registers a callback fired whenever online state changes.
func (c *HostController) SetOnStateChange(fn func(online bool)) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

// ComeOnline binds and starts the external client-facing Transport listener if currently offline.
func (c *HostController) ComeOnline(ctx context.Context) error {
	c.mu.Lock()
	if c.online {
		c.mu.Unlock()
		return nil
	}

	trCfg := c.transportCfg
	if trCfg.Mode == transport.ModeDirect && c.boundAddr != "" && strings.HasSuffix(trCfg.BindAddr, ":0") {
		trCfg.BindAddr = c.boundAddr
	}
	tr, err := transport.New(trCfg)
	if err != nil && trCfg.BindAddr != c.transportCfg.BindAddr {
		trCfg = c.transportCfg
		tr, err = transport.New(trCfg)
	}
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("api: init transport %s: %w", trCfg.Mode, err)
	}

	domain := c.domain
	trusted := c.trustedProxies
	c.mu.Unlock()

	ln, err := tr.Start(ctx)
	if err != nil && trCfg.Mode == transport.ModeDirect && trCfg.BindAddr != c.transportCfg.BindAddr {
		_ = tr.Close()
		if fallback, fbErr := transport.New(c.transportCfg); fbErr == nil {
			tr = fallback
			ln, err = tr.Start(ctx)
		}
	}
	if err != nil {
		_ = tr.Close()
		return fmt.Errorf("api: start client transport: %w", err)
	}

	srv := NewServer(ServerConfig{
		ListenAddr:        ln.Addr().String(),
		Domain:            domain,
		HeartbeatInterval: c.cfg.HeartbeatInterval,
		TrustedProxies:    trusted,
		PublicURL:         tr.PublicURL(),
		ForceHTTPS:        tr.IsTLS(),
		WebFS:             c.cfg.WebFS,
		Limiter:           c.cfg.Limiter,
		Auth:              c.auth,
		AuditDeduper:      c.auditDeduper,
		Media:             c.media,
	}, c.store, c.thumbs)

	done := make(chan error, 1)

	c.mu.Lock()
	if c.online {
		c.mu.Unlock()
		_ = tr.Close()
		return nil
	}
	c.server = srv
	c.activeTransport = tr
	if tr.Mode() == transport.ModeDirect && ln.Addr() != nil {
		c.boundAddr = ln.Addr().String()
	}
	c.serveDone = done
	c.online = true
	cb := c.onChange
	c.mu.Unlock()

	go func() {
		done <- srv.Serve(ln)
	}()

	if cb != nil {
		cb(true)
	}
	return nil
}

// GoOffline broadcasts shutting_down over active WebSockets, closes client connections, and stops listening.
func (c *HostController) GoOffline(ctx context.Context) error {
	c.mu.Lock()
	if !c.online || c.server == nil {
		c.mu.Unlock()
		return nil
	}
	srv := c.server
	tr := c.activeTransport
	done := c.serveDone
	c.online = false
	c.server = nil
	c.activeTransport = nil
	c.serveDone = nil
	cb := c.onChange
	c.mu.Unlock()

	shutdownErr := srv.Shutdown(ctx)
	var trErr error
	if tr != nil {
		trErr = tr.Close()
	}
	var serveErr error
	if done != nil {
		select {
		case serveErr = <-done:
		case <-ctx.Done():
			serveErr = ctx.Err()
		}
	}
	if cb != nil {
		cb(false)
	}
	if shutdownErr != nil {
		return shutdownErr
	}
	if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) {
		return serveErr
	}
	if trErr != nil && !errors.Is(trErr, net.ErrClosed) {
		return trErr
	}
	return nil
}

// UpdateTransport applies a new validated Transport config, cycling the external listener if currently online.
func (c *HostController) UpdateTransport(ctx context.Context, nextCfg transport.Config) (transport.Status, error) {
	if err := transport.ValidateConfig(nextCfg); err != nil {
		return transport.Status{}, err
	}
	trusted, err := tunnel.ParseTrustedProxies(nextCfg.TrustedProxies)
	if err != nil {
		return transport.Status{}, err
	}

	c.mu.Lock()
	prevCfg := c.transportCfg
	prevTrusted := c.trustedProxies
	wasOnline := c.online
	srv := c.server
	if nextCfg.BindAddr != prevCfg.BindAddr {
		c.boundAddr = ""
	}
	c.transportCfg = nextCfg
	c.trustedProxies = trusted
	c.mu.Unlock()

	if !wasOnline {
		return c.TransportStatus(), nil
	}
	if !transportRequiresRestart(prevCfg, nextCfg) {
		if srv != nil {
			srv.Hub().ConfigureOriginPolicy(trusted, c.PublicURL())
		}
		return c.TransportStatus(), nil
	}

	if err := c.GoOffline(ctx); err != nil {
		return c.TransportStatus(), err
	}
	if err := c.ComeOnline(ctx); err != nil {
		// Roll back to previous working transport if switching failed.
		c.mu.Lock()
		c.transportCfg = prevCfg
		c.trustedProxies = prevTrusted
		c.mu.Unlock()
		_ = c.ComeOnline(context.Background())
		return c.TransportStatus(), err
	}
	return c.TransportStatus(), nil
}

// TransportConfig returns a copy of the currently configured Transport settings.
func (c *HostController) TransportConfig() transport.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg := c.transportCfg
	cfg.TrustedProxies = append([]string(nil), c.transportCfg.TrustedProxies...)
	return cfg
}

// TransportStatus returns live status metadata for the active (or configured offline) Transport.
func (c *HostController) TransportStatus() transport.Status {
	c.mu.Lock()
	tr := c.activeTransport
	cfg := c.transportCfg
	bound := c.boundAddr
	c.mu.Unlock()

	if tr != nil {
		return tr.Status()
	}

	effAddr := bound
	if effAddr == "" {
		effAddr = cfg.BindAddr
	}
	pub := cfg.PublicURL
	if pub == "" && cfg.Mode == transport.ModeDirect {
		if d, err := transport.NewDirectTransport(cfg); err == nil {
			pub = d.PublicURL()
		}
	} else if pub == "" && cfg.Mode == transport.ModeTSNet {
		if cfg.TSNetFunnel {
			pub = fmt.Sprintf("https://%s.ts.net", transport.SanitizeTSNetHostname(cfg.TSNetHostname))
		} else {
			pub = fmt.Sprintf("http://%s", transport.SanitizeTSNetHostname(cfg.TSNetHostname))
		}
	}
	warning := ""
	if cfg.Mode == transport.ModeTSNet && cfg.TSNetFunnel {
		warning = transport.FunnelBandwidthWarning
	}
	return transport.Status{
		Mode:              cfg.Mode,
		Running:           false,
		BindAddr:          cfg.BindAddr,
		EffectiveBindAddr: effAddr,
		PublicURL:         pub,
		TrustedProxies:    append([]string(nil), cfg.TrustedProxies...),
		IsTLS:             cfg.Mode == transport.ModeTSNet && cfg.TSNetFunnel || strings.HasPrefix(strings.ToLower(pub), "https://"),
		TSNetHostname:     cfg.TSNetHostname,
		TSNetStateDir:     cfg.TSNetStateDir,
		TSNetFunnel:       cfg.TSNetFunnel,
		TailscaleState:    "Stopped",
		Warning:           warning,
	}
}

// IsOnline reports whether the external client Transport listener is accepting traffic.
func (c *HostController) IsOnline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.online
}

// BoundAddr returns the active or last-bound TCP address of the client listener.
func (c *HostController) BoundAddr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.boundAddr != "" {
		return c.boundAddr
	}
	return c.transportCfg.BindAddr
}

// PublicURL returns the resolved external browser-navigable URL for the client-facing listener.
func (c *HostController) PublicURL() string {
	return c.TransportStatus().PublicURL
}

// Domain returns the live Host workspace domain name.
func (c *HostController) Domain() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.domain
}

// SetDomain updates the live workspace domain name immediately across REST & WebSocket clients.
func (c *HostController) SetDomain(domain string) {
	c.mu.Lock()
	c.domain = domain
	srv := c.server
	c.mu.Unlock()
	if srv != nil {
		srv.SetDomain(domain)
	}
}

// ActiveClients returns the count of connected WebSocket clients.
func (c *HostController) ActiveClients() int {
	c.mu.Lock()
	srv := c.server
	c.mu.Unlock()
	if srv == nil {
		return 0
	}
	return srv.Hub().ActiveConnections()
}

// BroadcastCatalogUpdated notifies connected WebSocket clients that the shared catalog changed.
func (c *HostController) BroadcastCatalogUpdated() {
	c.mu.Lock()
	srv := c.server
	c.mu.Unlock()
	if srv != nil {
		srv.Hub().BroadcastCatalogUpdated()
	}
}

// DisconnectSession immediately kicks active WebSocket connections belonging to sessionID.
func (c *HostController) DisconnectSession(sessionID string) {
	c.mu.Lock()
	srv := c.server
	c.mu.Unlock()
	if srv != nil {
		srv.Hub().DisconnectSession(sessionID)
	}
}

// Limiter returns the shared Data Plane TransferLimiter.
func (c *HostController) Limiter() *TransferLimiter {
	return c.cfg.Limiter
}

// DataDir returns the resolved persistent HostShare data directory.
func (c *HostController) DataDir() string {
	return c.cfg.DataDir
}

func transportRequiresRestart(prev, next transport.Config) bool {
	if prev.Mode != next.Mode {
		return true
	}
	if next.Mode == transport.ModeTSNet {
		return prev.TSNetHostname != next.TSNetHostname ||
			prev.TSNetStateDir != next.TSNetStateDir ||
			prev.TSNetFunnel != next.TSNetFunnel ||
			prev.TSNetAuthKey != next.TSNetAuthKey
	}
	return prev.BindAddr != next.BindAddr ||
		prev.PublicURL != next.PublicURL ||
		!stringSlicesEqual(prev.TrustedProxies, next.TrustedProxies)
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
