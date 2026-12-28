package tunnel

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// Provider defines the Day-1 pluggable NAT/tunnel seam implemented in Milestone 4
// (e.g., Tailscale Funnel, Cloudflare Tunnel, or BYO reverse proxy).
type Provider interface {
	Name() string
	Start(ctx context.Context, localAddr string) (publicURL string, err error)
	Stop(ctx context.Context) error
}

// TrustedProxies determines whether X-Forwarded-* headers may be honored.
// By default (empty set), forwarded headers are ignored completely.
type TrustedProxies struct {
	nets []*net.IPNet
}

// ParseTrustedProxies parses CIDR ranges or single IP addresses into a TrustedProxies matcher.
func ParseTrustedProxies(entries []string) (*TrustedProxies, error) {
	nets := make([]*net.IPNet, 0, len(entries))
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if !strings.Contains(entry, "/") {
			ip := net.ParseIP(entry)
			if ip == nil {
				return nil, fmt.Errorf("tunnel: invalid trusted proxy IP %q", entry)
			}
			bits := 128
			if ip.To4() != nil {
				bits = 32
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, ipNet, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("tunnel: invalid trusted proxy CIDR %q: %w", entry, err)
		}
		nets = append(nets, ipNet)
	}
	return &TrustedProxies{nets: nets}, nil
}

// IsTrusted reports whether remoteAddr belongs to a configured trusted proxy range.
func (tp *TrustedProxies) IsTrusted(remoteAddr string) bool {
	if tp == nil || len(tp.nets) == 0 {
		return false
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range tp.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP returns the effective client IP, honoring X-Forwarded-For only from trusted proxies.
func (tp *TrustedProxies) ClientIP(r *http.Request) string {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	if tp.IsTrusted(r.RemoteAddr) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if candidate := strings.TrimSpace(parts[0]); net.ParseIP(candidate) != nil {
				return candidate
			}
		}
	}
	return host
}

// IsHTTPS reports whether the request arrived over direct TLS or via a trusted proxy
// asserting X-Forwarded-Proto: https.
func (tp *TrustedProxies) IsHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if tp.IsTrusted(r.RemoteAddr) {
		proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
		if idx := strings.IndexByte(proto, ','); idx >= 0 {
			proto = strings.TrimSpace(proto[:idx])
		}
		return strings.EqualFold(proto, "https")
	}
	return false
}

// EffectiveHost returns the request host, honoring X-Forwarded-Host only from trusted proxies.
func (tp *TrustedProxies) EffectiveHost(r *http.Request) string {
	if r == nil {
		return ""
	}
	if tp.IsTrusted(r.RemoteAddr) {
		if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			if idx := strings.IndexByte(xfh, ','); idx >= 0 {
				xfh = strings.TrimSpace(xfh[:idx])
			}
			if xfh != "" {
				return xfh
			}
		}
	}
	return strings.TrimSpace(r.Host)
}
