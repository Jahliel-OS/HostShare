package api

import (
	"bytes"
	"io"
	"log"
	"strings"
)

var tlsScannerNoisePatterns = []string{
	"EOF",
	"unsupported versions",
	"no cipher suite supported",
	"doesn't support any of the certificate's signature algorithms",
	"first record does not look like a TLS handshake",
	"client requested unsupported application protocols",
	"connection reset by peer",
}

// isTLSScannerNoise reports whether a Go net/http Server.ErrorLog message is
// expected internet-scanner TLS handshake noise rather than an actionable server error.
func isTLSScannerNoise(msg string) bool {
	if !strings.Contains(msg, "http: TLS handshake error") {
		return false
	}
	for _, pat := range tlsScannerNoisePatterns {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

type filteredLogWriter struct {
	dst *log.Logger
}

func (w filteredLogWriter) Write(p []byte) (int, error) {
	msg := string(bytes.TrimRight(p, "\r\n"))
	if isTLSScannerNoise(msg) {
		return len(p), nil
	}
	if w.dst != nil {
		w.dst.Print(msg)
		return len(p), nil
	}
	log.Print(msg)
	return len(p), nil
}

// newFilteredHTTPErrorLogger returns a logger suitable for http.Server.ErrorLog
// that suppresses expected internet-scanner TLS handshake spam while preserving
// genuine transport and server errors.
func newFilteredHTTPErrorLogger(dst *log.Logger) *log.Logger {
	var w io.Writer = filteredLogWriter{dst: dst}
	return log.New(w, "", 0)
}
