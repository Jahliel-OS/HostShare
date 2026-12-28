package tunnel_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"hostshare/internal/tunnel"
)

func TestTrustedProxiesIgnoreSpoofedHeadersByDefault(t *testing.T) {
	tp, err := tunnel.ParseTrustedProxies(nil)
	if err != nil {
		t.Fatalf("ParseTrustedProxies(nil): %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/files", nil)
	req.RemoteAddr = "192.168.1.50:54321"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")

	if got := tp.ClientIP(req); got != "192.168.1.50" {
		t.Fatalf("expected spoofed X-Forwarded-For ignored, got %q", got)
	}

	trusted, err := tunnel.ParseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1"})
	if err != nil {
		t.Fatalf("ParseTrustedProxies: %v", err)
	}
	req.RemoteAddr = "10.0.0.5:44444"
	if got := trusted.ClientIP(req); got != "203.0.113.9" {
		t.Fatalf("expected forwarded IP from trusted CIDR, got %q", got)
	}
}
