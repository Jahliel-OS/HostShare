package transport

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateConfig(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{
			name: "valid direct default",
			cfg: Config{
				Mode:           ModeDirect,
				BindAddr:       "127.0.0.1:8080",
				TrustedProxies: []string{"127.0.0.1/32"},
			},
		},
		{
			name: "valid direct with reverse proxy public url",
			cfg: Config{
				Mode:           ModeDirect,
				BindAddr:       "0.0.0.0:8080",
				PublicURL:      "https://media.example.com/",
				TrustedProxies: []string{"127.0.0.1/32", "10.0.0.0/8"},
			},
		},
		{
			name: "rejects unsupported mode",
			cfg: Config{
				Mode:     "cloudflare",
				BindAddr: "127.0.0.1:8080",
			},
			wantErr: true,
		},
		{
			name: "rejects bad trusted proxy cidr",
			cfg: Config{
				Mode:           ModeDirect,
				BindAddr:       "127.0.0.1:8080",
				TrustedProxies: []string{"not-a-cidr"},
			},
			wantErr: true,
		},
		{
			name: "rejects invalid public url scheme",
			cfg: Config{
				Mode:      ModeDirect,
				BindAddr:  "127.0.0.1:8080",
				PublicURL: "ftp://files.example.com",
			},
			wantErr: true,
		},
		{
			name: "valid tsnet private tailnet",
			cfg: Config{
				Mode:          ModeTSNet,
				TSNetHostname: "nerv-hq",
				TSNetStateDir: "/tmp/tsnet",
				TSNetFunnel:   false,
			},
		},
		{
			name: "rejects tsnet missing state dir",
			cfg: Config{
				Mode:          ModeTSNet,
				TSNetHostname: "nerv-hq",
				TSNetStateDir: "",
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateConfig(tc.cfg)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDirectTransportLifecycleAndPublicURL(t *testing.T) {
	tr, err := NewDirectTransport(Config{
		Mode:           ModeDirect,
		BindAddr:       "127.0.0.1:0",
		TrustedProxies: []string{"127.0.0.1/32"},
	})
	if err != nil {
		t.Fatalf("NewDirectTransport: %v", err)
	}

	ln, err := tr.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !strings.HasPrefix(tr.PublicURL(), "http://127.0.0.1:") {
		t.Fatalf("unexpected default PublicURL: %q", tr.PublicURL())
	}
	if tr.IsTLS() {
		t.Fatalf("plain direct transport should report IsTLS=false")
	}

	st := tr.Status()
	if !st.Running || st.Mode != ModeDirect || st.EffectiveBindAddr != ln.Addr().String() {
		t.Fatalf("unexpected direct status: %+v", st)
	}

	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if tr.Status().Running {
		t.Fatalf("expected Running=false after Close")
	}

	// Reverse-proxy HTTPS PublicURL override.
	proxyTr, err := NewDirectTransport(Config{
		Mode:      ModeDirect,
		BindAddr:  "127.0.0.1:0",
		PublicURL: "https://share.example.com/",
	})
	if err != nil {
		t.Fatalf("NewDirectTransport proxy: %v", err)
	}
	if proxyTr.PublicURL() != "https://share.example.com" || !proxyTr.IsTLS() {
		t.Fatalf("unexpected proxy PublicURL=%q IsTLS=%v", proxyTr.PublicURL(), proxyTr.IsTLS())
	}
}

type fakeTSNetBackend struct {
	mu            sync.Mutex
	started       bool
	closed        bool
	usedFunnel    bool
	usedPrivate   bool
	snapshot      tsnetSnapshot
	listener      net.Listener
	warmedDomains []string
}

func (f *fakeTSNetBackend) Start() error {
	f.mu.Lock()
	f.started = true
	f.mu.Unlock()
	return nil
}

func (f *fakeTSNetBackend) Listen(_, _ string) (net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.usedPrivate = true
	f.listener = ln
	f.mu.Unlock()
	return ln, nil
}

func (f *fakeTSNetBackend) ListenFunnel(_, _ string) (net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.usedFunnel = true
	f.listener = ln
	f.mu.Unlock()
	return ln, nil
}

func (f *fakeTSNetBackend) Status(_ context.Context) (tsnetSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshot, nil
}

func (f *fakeTSNetBackend) WarmCert(_ context.Context, domain string) error {
	f.mu.Lock()
	f.warmedDomains = append(f.warmedDomains, domain)
	f.mu.Unlock()
	return nil
}

func (f *fakeTSNetBackend) Close() error {
	f.mu.Lock()
	f.closed = true
	ln := f.listener
	f.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	return nil
}

func TestTSNetTransportMockedOfflineLifecycleAndFunnel(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "tsnet-state")

	// 1. Private Tailnet mode with NeedsLogin AuthURL surfaced.
	privateBackend := &fakeTSNetBackend{
		snapshot: tsnetSnapshot{
			BackendState: "NeedsLogin",
			AuthURL:      "https://login.tailscale.com/a/mock-node-123",
			DNSName:      "nerv-hq.tail12345.ts.net",
			IPs:          []string{"100.64.0.12"},
		},
	}
	trPrivate, err := newTSNetTransportWithFactory(Config{
		Mode:          ModeTSNet,
		TSNetHostname: "NERV HQ!",
		TSNetStateDir: stateDir,
		TSNetFunnel:   false,
	}, func(_ Config) tsnetBackend {
		return privateBackend
	})
	if err != nil {
		t.Fatalf("newTSNetTransport private: %v", err)
	}

	ln, err := trPrivate.Start(context.Background())
	if err != nil {
		t.Fatalf("trPrivate.Start: %v", err)
	}
	if ln == nil || !privateBackend.usedPrivate || privateBackend.usedFunnel {
		t.Fatalf("expected private listener without funnel")
	}
	st := trPrivate.Status()
	if !st.Running || st.TSNetHostname != "nerv-hq" || st.TailscaleState != "NeedsLogin" ||
		st.TailscaleAuthURL != "https://login.tailscale.com/a/mock-node-123" ||
		st.PublicURL != "http://nerv-hq.tail12345.ts.net" || st.IsTLS || st.Warning != "" {
		t.Fatalf("unexpected private tsnet status: %+v", st)
	}
	if err := trPrivate.Close(); err != nil {
		t.Fatalf("trPrivate.Close: %v", err)
	}
	if !privateBackend.closed || trPrivate.Status().Running {
		t.Fatalf("expected clean close of private tsnet backend")
	}

	// 2. Funnel mode reports HTTPS *.ts.net URL, IsTLS=true, and Funnel bandwidth warning.
	funnelBackend := &fakeTSNetBackend{
		snapshot: tsnetSnapshot{
			BackendState: "Running",
			DNSName:      "nerv-hq.tail12345.ts.net",
			IPs:          []string{"100.64.0.12"},
		},
	}
	trFunnel, err := newTSNetTransportWithFactory(Config{
		Mode:          ModeTSNet,
		TSNetHostname: "nerv-hq",
		TSNetStateDir: stateDir,
		TSNetFunnel:   true,
	}, func(_ Config) tsnetBackend {
		return funnelBackend
	})
	if err != nil {
		t.Fatalf("newTSNetTransport funnel: %v", err)
	}

	if _, err := trFunnel.Start(context.Background()); err != nil {
		t.Fatalf("trFunnel.Start: %v", err)
	}
	defer trFunnel.Close()

	fst := trFunnel.Status()
	if !funnelBackend.usedFunnel || !fst.IsTLS || fst.PublicURL != "https://nerv-hq.tail12345.ts.net" || fst.Warning == "" {
		t.Fatalf("unexpected funnel tsnet status: %+v", fst)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		funnelBackend.mu.Lock()
		warmed := len(funnelBackend.warmedDomains)
		funnelBackend.mu.Unlock()
		if warmed > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	funnelBackend.mu.Lock()
	warmed := append([]string(nil), funnelBackend.warmedDomains...)
	funnelBackend.mu.Unlock()
	if len(warmed) != 1 || warmed[0] != "nerv-hq.tail12345.ts.net" {
		t.Fatalf("expected funnel cert pre-warm for nerv-hq.tail12345.ts.net, got %v", warmed)
	}
}
