package transport

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
)

// DirectTransport serves clients over a standard TCP listener for LAN, port-forwarding,
// or an external reverse proxy (Caddy/Nginx/VPS tunnel).
type DirectTransport struct {
	cfg           Config
	configuredURL string

	mu        sync.Mutex
	listener  net.Listener
	boundAddr string
	running   bool
}

// NewDirectTransport creates a validated DirectTransport instance.
func NewDirectTransport(cfg Config) (*DirectTransport, error) {
	cfg.Mode = ModeDirect
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	normURL, err := normalizePublicURL(cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	return &DirectTransport{
		cfg:           cfg,
		configuredURL: normURL,
	}, nil
}

func (d *DirectTransport) Mode() string {
	return ModeDirect
}

func (d *DirectTransport) Start(_ context.Context) (net.Listener, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.running && d.listener != nil {
		return d.listener, nil
	}

	targetAddr := strings.TrimSpace(d.cfg.BindAddr)
	if d.boundAddr != "" && strings.HasSuffix(targetAddr, ":0") {
		targetAddr = d.boundAddr
	}
	ln, err := net.Listen("tcp", targetAddr)
	if err != nil && targetAddr != d.cfg.BindAddr {
		ln, err = net.Listen("tcp", d.cfg.BindAddr)
	}
	if err != nil {
		return nil, fmt.Errorf("transport: direct listen %s: %w", targetAddr, err)
	}

	d.listener = ln
	d.boundAddr = ln.Addr().String()
	d.running = true
	return ln, nil
}

func (d *DirectTransport) PublicURL() string {
	d.mu.Lock()
	bound := d.boundAddr
	d.mu.Unlock()

	if d.configuredURL != "" {
		return d.configuredURL
	}
	addr := bound
	if addr == "" {
		addr = d.cfg.BindAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func (d *DirectTransport) IsTLS() bool {
	return strings.HasPrefix(strings.ToLower(d.configuredURL), "https://")
}

func (d *DirectTransport) Status() Status {
	d.mu.Lock()
	running := d.running
	bound := d.boundAddr
	d.mu.Unlock()

	if bound == "" {
		bound = d.cfg.BindAddr
	}
	return Status{
		Mode:              ModeDirect,
		Running:           running,
		BindAddr:          d.cfg.BindAddr,
		EffectiveBindAddr: bound,
		PublicURL:         d.PublicURL(),
		TrustedProxies:    cloneStrings(d.cfg.TrustedProxies),
		IsTLS:             d.IsTLS(),
		TSNetHostname:     d.cfg.TSNetHostname,
		TSNetStateDir:     d.cfg.TSNetStateDir,
		TSNetFunnel:       d.cfg.TSNetFunnel,
	}
}

func (d *DirectTransport) Close() error {
	d.mu.Lock()
	ln := d.listener
	d.listener = nil
	d.running = false
	d.mu.Unlock()

	if ln != nil {
		return ln.Close()
	}
	return nil
}
