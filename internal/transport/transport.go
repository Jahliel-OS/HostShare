package transport

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	"hostshare/internal/tunnel"
)

const (
	ModeDirect = "direct"
	ModeTSNet  = "tsnet"

	// FunnelBandwidthWarning explains relay throughput limitations when Tailscale Funnel is enabled.
	FunnelBandwidthWarning = "Tailscale Funnel routes public traffic through Tailscale relay servers, which can cap throughput for large HD/4K movies. Prefer Private Tailnet or Direct/Reverse Proxy for uncapped streaming."
)

// Config configures the external client-facing Transport listener.
// Host Admin routes are NEVER mounted on a Transport listener.
type Config struct {
	Mode           string
	BindAddr       string
	PublicURL      string
	TrustedProxies []string
	TSNetHostname  string
	TSNetStateDir  string
	TSNetFunnel    bool
	TSNetAuthKey   string
}

// Status describes live state of the active Transport for the Host Admin API.
type Status struct {
	Mode              string   `json:"mode"`
	Running           bool     `json:"running"`
	BindAddr          string   `json:"bind_addr"`
	EffectiveBindAddr string   `json:"effective_bind_addr"`
	PublicURL         string   `json:"public_url"`
	TrustedProxies    []string `json:"trusted_proxies"`
	IsTLS             bool     `json:"is_tls"`
	TSNetHostname     string   `json:"tsnet_hostname"`
	TSNetStateDir     string   `json:"tsnet_state_dir"`
	TSNetFunnel       bool     `json:"tsnet_funnel"`
	TailscaleState    string   `json:"tailscale_state,omitempty"`
	TailscaleAuthURL  string   `json:"tailscale_auth_url,omitempty"`
	TailscaleDNSName  string   `json:"tailscale_dns_name,omitempty"`
	TailscaleIPs      []string `json:"tailscale_ips,omitempty"`
	Warning           string   `json:"warning,omitempty"`
	LastError         string   `json:"last_error,omitempty"`
}

// Transport provides a pluggable external client net.Listener and resolved PublicURL.
type Transport interface {
	Mode() string
	Start(ctx context.Context) (net.Listener, error)
	PublicURL() string
	IsTLS() bool
	Status() Status
	Close() error
}

// ValidateConfig checks transport mode, listen addresses, proxy CIDRs, and tsnet fields.
func ValidateConfig(cfg Config) error {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = ModeDirect
	}
	if mode != ModeDirect && mode != ModeTSNet {
		return fmt.Errorf("transport: unsupported mode %q (must be %q or %q)", cfg.Mode, ModeDirect, ModeTSNet)
	}

	if _, err := tunnel.ParseTrustedProxies(cfg.TrustedProxies); err != nil {
		return fmt.Errorf("transport: %w", err)
	}

	if cfg.PublicURL != "" {
		if _, err := normalizePublicURL(cfg.PublicURL); err != nil {
			return err
		}
	}

	switch mode {
	case ModeDirect:
		addr := strings.TrimSpace(cfg.BindAddr)
		if addr == "" {
			return fmt.Errorf("transport: direct mode requires a bind address")
		}
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return fmt.Errorf("transport: invalid bind address %q: %w", addr, err)
		}
	case ModeTSNet:
		host := SanitizeTSNetHostname(cfg.TSNetHostname)
		if host == "" {
			return fmt.Errorf("transport: tsnet mode requires a valid hostname")
		}
		if strings.TrimSpace(cfg.TSNetStateDir) == "" {
			return fmt.Errorf("transport: tsnet mode requires a state directory")
		}
	}
	return nil
}

// New constructs a DirectTransport or TSNetTransport from a validated Config.
func New(cfg Config) (Transport, error) {
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = ModeDirect
	}
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	switch cfg.Mode {
	case ModeDirect:
		return NewDirectTransport(cfg)
	case ModeTSNet:
		return NewTSNetTransport(cfg)
	default:
		return nil, fmt.Errorf("transport: unsupported mode %q", cfg.Mode)
	}
}

// SanitizeTSNetHostname converts an arbitrary domain label into a valid DNS hostname label (<= 63 chars).
func SanitizeTSNetHostname(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	b.Grow(len(lower))
	lastDash := false
	for _, r := range lower {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 63 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func normalizePublicURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("transport: invalid public_url %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("transport: public_url %q must include http:// or https:// scheme and host", raw)
	}
	u.Scheme = scheme
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func cloneStrings(src []string) []string {
	if len(src) == 0 {
		return []string{}
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}
