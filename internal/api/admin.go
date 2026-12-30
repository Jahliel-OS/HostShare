package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"hostshare/internal/auth"
	"hostshare/internal/autostart"
	"hostshare/internal/catalog"
	"hostshare/internal/config"
	"hostshare/internal/media"
	"hostshare/internal/store"
)

// AdminServerConfig configures the localhost-only Host Admin API & Console listener.
type AdminServerConfig struct {
	ListenAddr       string
	WebFS            fs.FS
	Auth             *auth.Service
	Media            *media.Service
	OnSettingsChange func()
}

// AdminServer serves /admin/api/v1/* and the Host Admin UI strictly on a loopback listener.
type AdminServer struct {
	listenAddr       string
	store            *store.Store
	indexer          *catalog.Indexer
	watcher          *catalog.Watcher
	host             *HostController
	autostart        autostart.Manager
	auth             *auth.Service
	media            *media.Service
	onSettingsChange func()

	handler    http.Handler
	httpServer *http.Server
}

// NewAdminServer builds an isolated Host Admin HTTP server bound strictly to loopback.
func NewAdminServer(
	cfg AdminServerConfig,
	st *store.Store,
	indexer *catalog.Indexer,
	watcher *catalog.Watcher,
	host *HostController,
	auto autostart.Manager,
) (*AdminServer, error) {
	if cfg.ListenAddr != "" {
		if err := config.ValidateLoopbackAddr(cfg.ListenAddr); err != nil {
			return nil, err
		}
	}
	if auto == nil {
		auto = autostart.NewMemoryManager(false)
	}

	a := &AdminServer{
		listenAddr:       cfg.ListenAddr,
		store:            st,
		indexer:          indexer,
		watcher:          watcher,
		host:             host,
		autostart:        auto,
		auth:             cfg.Auth,
		media:            cfg.Media,
		onSettingsChange: cfg.OnSettingsChange,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/api/v1/telemetry", a.handleTelemetry)
	mux.HandleFunc("GET /admin/api/v1/folders", a.handleListFolders)
	mux.HandleFunc("POST /admin/api/v1/folders", a.handleAddFolder)
	mux.HandleFunc("DELETE /admin/api/v1/folders/{id}", a.handleDeleteFolder)
	mux.HandleFunc("DELETE /admin/api/v1/folders", a.handleDeleteFolder)
	mux.HandleFunc("POST /admin/api/v1/folders/rescan", a.handleRescanFolders)
	mux.HandleFunc("GET /admin/api/v1/requests", a.handleListRequests)
	mux.HandleFunc("GET /admin/api/v1/requests/{id}", a.handleGetRequest)
	mux.HandleFunc("PATCH /admin/api/v1/requests/{id}", a.handlePatchRequest)
	mux.HandleFunc("GET /admin/api/v1/settings", a.handleGetSettings)
	mux.HandleFunc("POST /admin/api/v1/settings", a.handleUpdateSettings)
	mux.HandleFunc("POST /admin/api/v1/power", a.handlePower)
	mux.HandleFunc("GET /admin/api/v1/auth", a.handleGetAuth)
	mux.HandleFunc("POST /admin/api/v1/auth", a.handleUpdateAuth)
	mux.HandleFunc("POST /admin/api/v1/auth/rotate", a.handleRotateDynamicCode)
	mux.HandleFunc("GET /admin/api/v1/sessions", a.handleListSessions)
	mux.HandleFunc("DELETE /admin/api/v1/sessions/{id}", a.handleRevokeSession)
	mux.HandleFunc("GET /admin/api/v1/audit", a.handleListAudit)
	mux.HandleFunc("GET /admin/api/v1/transport", a.handleGetTransport)
	mux.HandleFunc("POST /admin/api/v1/transport", a.handleUpdateTransport)
	mux.HandleFunc("GET /admin/api/v1/transcode", a.handleGetTranscode)
	mux.HandleFunc("POST /admin/api/v1/transcode", a.handleUpdateTranscode)
	mux.HandleFunc("POST /admin/api/v1/transcode/probe", a.handleProbeTranscode)

	if cfg.WebFS != nil {
		mux.Handle("/", newAdminSPAHandler(cfg.WebFS))
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
		})
	}

	a.handler = rejectPathTraversal(requireDirectLoopback(mux))
	a.httpServer = &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           a.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          newFilteredHTTPErrorLogger(nil),
	}
	return a, nil
}

// Handler returns the guarded Admin HTTP handler (useful for unit tests).
func (a *AdminServer) Handler() http.Handler {
	return a.handler
}

// Serve serves admin traffic on a verified loopback net.Listener.
func (a *AdminServer) Serve(ln net.Listener) error {
	if err := config.ValidateLoopbackAddr(ln.Addr().String()); err != nil {
		return err
	}
	err := a.httpServer.Serve(ln)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("api: admin serve: %w", err)
	}
	return nil
}

// Shutdown gracefully drains the Admin HTTP server.
func (a *AdminServer) Shutdown(ctx context.Context) error {
	if err := a.httpServer.Shutdown(ctx); err != nil {
		return fmt.Errorf("api: admin shutdown: %w", err)
	}
	return nil
}

var forbiddenForwardedHeaders = []string{
	"Forwarded",
	"X-Forwarded-For",
	"X-Forwarded-Host",
	"X-Forwarded-Proto",
	"X-Real-IP",
	"CF-Connecting-IP",
}

// requireDirectLoopback enforces AGENTS.md §4 strict admin isolation:
// direct loopback clients only, with zero forwarded/proxy headers.
func requireDirectLoopback(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, hdr := range forbiddenForwardedHeaders {
			if strings.TrimSpace(r.Header.Get(hdr)) != "" {
				writeError(w, http.StatusForbidden, "forwarded_not_allowed", "admin endpoints reject proxied or forwarded requests")
				return
			}
		}

		host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
		if err != nil {
			host = strings.TrimSpace(r.RemoteAddr)
		}
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			writeError(w, http.StatusForbidden, "loopback_only", "admin endpoints accept direct loopback connections only")
			return
		}

		next.ServeHTTP(w, r)
	})
}
