package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"hostshare/internal/auth"
	"hostshare/internal/media"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
	"hostshare/internal/tunnel"
)

// ServerConfig configures the Option A HTTP + WebSocket Host server.
type ServerConfig struct {
	ListenAddr        string
	Domain            string
	HeartbeatInterval time.Duration
	TrustedProxies    *tunnel.TrustedProxies
	PublicURL         string
	ForceHTTPS        bool
	WebFS             fs.FS
	Limiter           *TransferLimiter
	Auth              *auth.Service
	AuditDeduper      *TransferAuditDeduper
	Media             *media.Service
}

// Server exposes the Option A Control Plane and Data Plane endpoints.
type Server struct {
	domainMu       sync.RWMutex
	domain         string
	store          *store.Store
	thumbs         *thumbs.Service
	media          *media.Service
	auth           *auth.Service
	trustedProxies *tunnel.TrustedProxies
	forceHTTPS     bool
	limiter        *TransferLimiter
	auditDeduper   *TransferAuditDeduper
	hub            *WSHub
	handler        http.Handler
	httpServer     *http.Server
}

// NewServer constructs a configured Option A HTTP + WebSocket server.
func NewServer(cfg ServerConfig, st *store.Store, thumbSvc *thumbs.Service) *Server {
	hub := NewWSHub(cfg.Domain, cfg.HeartbeatInterval)
	hub.ConfigureOriginPolicy(cfg.TrustedProxies, cfg.PublicURL)
	limiter := cfg.Limiter
	if limiter == nil {
		limiter = NewTransferLimiter(0, 0)
	}
	deduper := cfg.AuditDeduper
	if deduper == nil {
		deduper = NewTransferAuditDeduper(0, nil)
	}
	s := &Server{
		domain:         cfg.Domain,
		store:          st,
		thumbs:         thumbSvc,
		media:          cfg.Media,
		auth:           cfg.Auth,
		trustedProxies: cfg.TrustedProxies,
		forceHTTPS:     cfg.ForceHTTPS,
		limiter:        limiter,
		auditDeduper:   deduper,
		hub:            hub,
	}

	mux := http.NewServeMux()
	// Pre-auth public discovery & session endpoints.
	mux.HandleFunc("GET /api/v1/host/info", s.handleHostInfo)
	mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)

	// Authenticated Client Control Plane & Data Plane endpoints.
	mux.HandleFunc("GET /api/v1/files", s.requireSession(s.handleListFiles))
	mux.HandleFunc("GET /api/v1/folders", s.requireSession(s.handleListFolders))
	mux.HandleFunc("GET /api/v1/files/{id}/content", s.requireSession(s.handleFileContent))
	mux.HandleFunc("GET /api/v1/files/{id}/thumb", s.requireSession(s.handleFileThumb))
	mux.HandleFunc("GET /api/v1/files/{id}/media-info", s.requireSession(s.handleFileMediaInfo))
	mux.HandleFunc("GET /api/v1/files/{id}/hls/{quality}/{asset}", s.requireSession(s.handleFileHLS))
	mux.HandleFunc("GET /api/v1/files/{id}/subtitles/{track}", s.requireSession(s.handleFileSubtitle))
	mux.HandleFunc("GET /api/v1/files/{id}/preview", s.requireSession(s.handleFilePreview))
	mux.HandleFunc("POST /api/v1/requests", s.requireSession(s.handleCreateRequest))
	mux.HandleFunc("GET /api/v1/watched", s.requireSession(s.handleListWatched))
	mux.HandleFunc("PUT /api/v1/watched/{id}", s.requireSession(s.handleUpsertWatched))
	mux.HandleFunc("GET /api/v1/ws", s.requireSession(s.hub.HandleWS))
	if cfg.WebFS != nil {
		mux.Handle("/", newSPAHandler(cfg.WebFS))
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		})
	}

	s.handler = rejectPathTraversal(mux)
	s.httpServer = &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          newFilteredHTTPErrorLogger(nil),
	}
	return s
}

// Handler returns the root HTTP handler (useful for testing).
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Hub returns the Control Plane WebSocket hub.
func (s *Server) Hub() *WSHub {
	return s.hub
}

// Limiter returns the Data Plane transfer limiter & throughput meter.
func (s *Server) Limiter() *TransferLimiter {
	return s.limiter
}

// Domain returns the current workspace domain name.
func (s *Server) Domain() string {
	s.domainMu.RLock()
	defer s.domainMu.RUnlock()
	return s.domain
}

// SetDomain updates the workspace domain name across REST and WebSocket endpoints.
func (s *Server) SetDomain(domain string) {
	s.domainMu.Lock()
	s.domain = domain
	s.domainMu.Unlock()
	s.hub.SetDomain(domain)
}

// Serve runs the HTTP server on an existing net.Listener.
func (s *Server) Serve(ln net.Listener) error {
	err := s.httpServer.Serve(ln)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("api: serve: %w", err)
	}
	return nil
}

// ListenAndServe binds ListenAddr and serves requests until Shutdown is called.
func (s *Server) ListenAndServe() error {
	err := s.httpServer.ListenAndServe()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("api: listen and serve: %w", err)
	}
	return nil
}

// Shutdown notifies active WebSocket clients of shutting_down status before draining HTTP connections.
func (s *Server) Shutdown(ctx context.Context) error {
	wsCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		wsCtx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	s.hub.Shutdown(wsCtx)

	if err := s.httpServer.Shutdown(ctx); err != nil {
		return fmt.Errorf("api: http shutdown: %w", err)
	}
	return nil
}

// rejectPathTraversal blocks raw or percent-encoded directory traversal probes before ServeMux redirects them.
func rejectPathTraversal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasTraversalAttempt(r.URL.Path) || hasTraversalAttempt(r.URL.RawPath) || hasTraversalAttempt(r.RequestURI) {
			writeError(w, http.StatusBadRequest, "invalid_path", "path traversal is not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hasTraversalAttempt(raw string) bool {
	if raw == "" {
		return false
	}
	pathOnly := raw
	if idx := strings.IndexByte(pathOnly, '?'); idx >= 0 {
		pathOnly = pathOnly[:idx]
	}
	lower := strings.ToLower(pathOnly)
	if strings.Contains(lower, "\\") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return true
	}
	if strings.Contains(lower, "%2e%2e") || strings.Contains(lower, "..%2f") || strings.Contains(lower, "%2f..") {
		return true
	}
	for _, seg := range strings.Split(pathOnly, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
