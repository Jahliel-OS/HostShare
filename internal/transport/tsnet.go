package transport

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"tailscale.com/tsnet"
)

type tsnetSnapshot struct {
	BackendState string
	AuthURL      string
	DNSName      string
	IPs          []string
}

type tsnetBackend interface {
	Start() error
	Listen(network, addr string) (net.Listener, error)
	ListenFunnel(network, addr string) (net.Listener, error)
	Status(ctx context.Context) (tsnetSnapshot, error)
	WarmCert(ctx context.Context, domain string) error
	Close() error
}

type tsnetBackendFactory func(cfg Config) tsnetBackend

type realTSNetBackend struct {
	srv *tsnet.Server
}

func newRealTSNetBackend(cfg Config) tsnetBackend {
	return &realTSNetBackend{
		srv: &tsnet.Server{
			Hostname: SanitizeTSNetHostname(cfg.TSNetHostname),
			Dir:      cfg.TSNetStateDir,
			AuthKey:  cfg.TSNetAuthKey,
			Logf:     func(string, ...any) {},
		},
	}
}

func (b *realTSNetBackend) Start() error {
	return b.srv.Start()
}

func (b *realTSNetBackend) Listen(network, addr string) (net.Listener, error) {
	return b.srv.Listen(network, addr)
}

func (b *realTSNetBackend) ListenFunnel(network, addr string) (net.Listener, error) {
	return b.srv.ListenFunnel(network, addr)
}

func (b *realTSNetBackend) Status(ctx context.Context) (tsnetSnapshot, error) {
	lc, err := b.srv.LocalClient()
	if err != nil {
		return tsnetSnapshot{}, err
	}
	st, err := lc.StatusWithoutPeers(ctx)
	if err != nil {
		return tsnetSnapshot{}, err
	}
	snap := tsnetSnapshot{
		BackendState: st.BackendState,
		AuthURL:      st.AuthURL,
	}
	if st.Self != nil {
		snap.DNSName = strings.TrimSuffix(st.Self.DNSName, ".")
		for _, ip := range st.Self.TailscaleIPs {
			snap.IPs = append(snap.IPs, ip.String())
		}
	}
	return snap, nil
}

func (b *realTSNetBackend) Close() error {
	return b.srv.Close()
}

func (b *realTSNetBackend) WarmCert(ctx context.Context, domain string) error {
	lc, err := b.srv.LocalClient()
	if err != nil {
		return err
	}
	_, _, err = lc.CertPair(ctx, domain)
	return err
}

// TSNetTransport exposes the Client listener via an embedded Tailscale node (`tailscale.com/tsnet`)
// supporting both Private Tailnet P2P streaming and optional Tailscale Funnel public HTTPS access.
type TSNetTransport struct {
	cfg     Config
	factory tsnetBackendFactory

	mu       sync.Mutex
	backend  tsnetBackend
	listener net.Listener
	running  bool
	state    string
	authURL  string
	dnsName  string
	ips        []string
	lastErr    string
	certWarmed bool
	cancel     context.CancelFunc
}

// NewTSNetTransport constructs a validated embedded Tailscale transport.
func NewTSNetTransport(cfg Config) (*TSNetTransport, error) {
	return newTSNetTransportWithFactory(cfg, newRealTSNetBackend)
}

func newTSNetTransportWithFactory(cfg Config, factory tsnetBackendFactory) (*TSNetTransport, error) {
	cfg.Mode = ModeTSNet
	cfg.TSNetHostname = SanitizeTSNetHostname(cfg.TSNetHostname)
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	return &TSNetTransport{
		cfg:     cfg,
		factory: factory,
		state:   "Stopped",
	}, nil
}

func (t *TSNetTransport) Mode() string {
	return ModeTSNet
}

func (t *TSNetTransport) Start(ctx context.Context) (net.Listener, error) {
	t.mu.Lock()
	if t.running && t.listener != nil {
		ln := t.listener
		t.mu.Unlock()
		return ln, nil
	}
	t.state = "Starting"
	t.lastErr = ""
	t.mu.Unlock()

	if err := os.MkdirAll(t.cfg.TSNetStateDir, 0o700); err != nil {
		t.setError(fmt.Errorf("transport: create tsnet state dir: %w", err))
		return nil, fmt.Errorf("transport: create tsnet state dir: %w", err)
	}

	backend := t.factory(t.cfg)
	if err := backend.Start(); err != nil {
		_ = backend.Close()
		t.setError(err)
		return nil, fmt.Errorf("transport: start tsnet node: %w", err)
	}

	var (
		ln  net.Listener
		err error
	)
	if t.cfg.TSNetFunnel {
		ln, err = backend.ListenFunnel("tcp", ":443")
	} else {
		ln, err = backend.Listen("tcp", ":80")
	}
	if err != nil {
		_ = backend.Close()
		t.setError(err)
		return nil, fmt.Errorf("transport: open tsnet listener: %w", err)
	}

	pollCtx, cancel := context.WithCancel(context.Background())

	t.mu.Lock()
	t.backend = backend
	t.listener = ln
	t.running = true
	t.cancel = cancel
	t.mu.Unlock()

	// Perform one immediate status probe within ctx so auth URL or DNS name is captured quickly.
	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
	snap := t.refreshStatusOnce(probeCtx, backend)
	probeCancel()
	if t.cfg.TSNetFunnel && snap.BackendState == "Running" && snap.DNSName != "" {
		go t.ensureCertWarmed(pollCtx, backend, snap.DNSName)
	}

	go t.pollStatusLoop(pollCtx, backend)
	return ln, nil
}

func (t *TSNetTransport) PublicURL() string {
	t.mu.Lock()
	dns := t.dnsName
	ips := append([]string(nil), t.ips...)
	t.mu.Unlock()

	if t.cfg.TSNetFunnel {
		if dns != "" {
			return "https://" + dns
		}
		return fmt.Sprintf("https://%s.ts.net", t.cfg.TSNetHostname)
	}
	if dns != "" {
		return "http://" + dns
	}
	if len(ips) > 0 {
		return "http://" + ips[0]
	}
	return fmt.Sprintf("http://%s", t.cfg.TSNetHostname)
}

func (t *TSNetTransport) IsTLS() bool {
	return t.cfg.TSNetFunnel
}

func (t *TSNetTransport) Status() Status {
	t.mu.Lock()
	running := t.running
	state := t.state
	authURL := t.authURL
	dns := t.dnsName
	ips := cloneStrings(t.ips)
	lastErr := t.lastErr
	var effAddr string
	if t.listener != nil && t.listener.Addr() != nil {
		effAddr = t.listener.Addr().String()
	}
	t.mu.Unlock()

	warning := ""
	if t.cfg.TSNetFunnel {
		warning = FunnelBandwidthWarning
	}
	return Status{
		Mode:              ModeTSNet,
		Running:           running,
		BindAddr:          t.cfg.BindAddr,
		EffectiveBindAddr: effAddr,
		PublicURL:         t.PublicURL(),
		TrustedProxies:    cloneStrings(t.cfg.TrustedProxies),
		IsTLS:             t.IsTLS(),
		TSNetHostname:     t.cfg.TSNetHostname,
		TSNetStateDir:     t.cfg.TSNetStateDir,
		TSNetFunnel:       t.cfg.TSNetFunnel,
		TailscaleState:    state,
		TailscaleAuthURL:  authURL,
		TailscaleDNSName:  dns,
		TailscaleIPs:      ips,
		Warning:           warning,
		LastError:         lastErr,
	}
}

func (t *TSNetTransport) Close() error {
	t.mu.Lock()
	cancel := t.cancel
	ln := t.listener
	backend := t.backend
	t.cancel = nil
	t.listener = nil
	t.backend = nil
	t.running = false
	t.certWarmed = false
	t.state = "Stopped"
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var firstErr error
	if ln != nil {
		if err := ln.Close(); err != nil {
			firstErr = err
		}
	}
	if backend != nil {
		if err := backend.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (t *TSNetTransport) pollStatusLoop(ctx context.Context, backend tsnetBackend) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	slowed := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			snap := t.refreshStatusOnce(probeCtx, backend)
			cancel()
			if t.cfg.TSNetFunnel && snap.BackendState == "Running" && snap.DNSName != "" {
				t.ensureCertWarmed(ctx, backend, snap.DNSName)
			}
			if !slowed && snap.BackendState == "Running" && snap.DNSName != "" {
				ticker.Reset(15 * time.Second)
				slowed = true
			}
		}
	}
}

func (t *TSNetTransport) ensureCertWarmed(ctx context.Context, backend tsnetBackend, domain string) {
	t.mu.Lock()
	already := t.certWarmed
	t.mu.Unlock()
	if already || strings.TrimSpace(domain) == "" {
		return
	}
	warmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := backend.WarmCert(warmCtx, domain); err != nil {
		t.mu.Lock()
		t.lastErr = fmt.Sprintf("tls cert warm: %v", err)
		t.mu.Unlock()
		return
	}
	t.mu.Lock()
	t.certWarmed = true
	if strings.HasPrefix(t.lastErr, "tls cert warm:") {
		t.lastErr = ""
	}
	t.mu.Unlock()
}

func (t *TSNetTransport) refreshStatusOnce(ctx context.Context, backend tsnetBackend) tsnetSnapshot {
	snap, err := backend.Status(ctx)
	if err != nil {
		t.mu.Lock()
		t.lastErr = err.Error()
		t.mu.Unlock()
		return tsnetSnapshot{}
	}
	t.mu.Lock()
	if snap.BackendState != "" {
		t.state = snap.BackendState
	}
	if snap.BackendState == "Running" && !strings.HasPrefix(t.lastErr, "tls cert warm:") {
		t.lastErr = ""
	}
	t.authURL = snap.AuthURL
	if snap.DNSName != "" {
		t.dnsName = snap.DNSName
	}
	if len(snap.IPs) > 0 {
		t.ips = cloneStrings(snap.IPs)
	}
	t.mu.Unlock()
	return snap
}

func (t *TSNetTransport) setError(err error) {
	t.mu.Lock()
	t.state = "Error"
	t.lastErr = err.Error()
	t.mu.Unlock()
}
