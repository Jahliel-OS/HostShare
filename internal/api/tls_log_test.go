package api

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestFilteredHTTPErrorLogger(t *testing.T) {
	var buf bytes.Buffer
	dst := log.New(&buf, "", 0)
	filtered := newFilteredHTTPErrorLogger(dst)

	noisy := []string{
		"http: TLS handshake error from 1.2.3.4:54321: EOF",
		"http: TLS handshake error from 1.2.3.4:54321: tls: client offered only unsupported versions: [301]",
		"http: TLS handshake error from 1.2.3.4:54321: tls: no cipher suite supported by both client and server",
		"http: TLS handshake error from 1.2.3.4:54321: tls: client doesn't support any of the certificate's signature algorithms",
		"http: TLS handshake error from 1.2.3.4:54321: tls: first record does not look like a TLS handshake",
		"http: TLS handshake error from 1.2.3.4:54321: read tcp 127.0.0.1:443->1.2.3.4:54321: connection reset by peer",
	}
	for _, msg := range noisy {
		filtered.Print(msg)
	}
	if buf.Len() != 0 {
		t.Fatalf("expected scanner noise to be suppressed, got %q", buf.String())
	}

	genuine := []string{
		"http: Accept error: accept tcp 127.0.0.1:8080: too many open files",
		"http: TLS handshake error from 10.0.0.2:12345: remote error: tls: bad certificate",
		"http: panic serving 10.0.0.2:12345: nil pointer dereference",
	}
	for _, msg := range genuine {
		filtered.Print(msg)
	}
	out := buf.String()
	for _, msg := range genuine {
		if !strings.Contains(out, msg) {
			t.Fatalf("expected genuine error %q to be preserved in %q", msg, out)
		}
	}
}
