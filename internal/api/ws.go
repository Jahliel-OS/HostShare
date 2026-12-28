package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"hostshare/internal/tunnel"
)

// HostStatusEvent matches the Option A Control Plane WebSocket heartbeat schema.
type HostStatusEvent struct {
	Type      string `json:"type"`
	Status    string `json:"status"`
	Domain    string `json:"domain"`
	Timestamp string `json:"timestamp"`
}

// CatalogUpdatedEvent notifies connected clients that shared files changed on the Host.
type CatalogUpdatedEvent struct {
	Type      string `json:"type"`
	Domain    string `json:"domain"`
	Timestamp string `json:"timestamp"`
}

// SessionRevokedEvent notifies a kicked WebSocket client that its session was revoked.
type SessionRevokedEvent struct {
	Type      string `json:"type"`
	Reason    string `json:"reason"`
	Timestamp string `json:"timestamp"`
}

type wsClient struct {
	conn      *websocket.Conn
	sessionID string
	writeMu   sync.Mutex
	closed    atomic.Bool
}

func (c *wsClient) writeText(ctx context.Context, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return nil
	}
	return c.conn.Write(ctx, websocket.MessageText, payload)
}

func (c *wsClient) closeWithNotice(ctx context.Context, payload []byte, code websocket.StatusCode, reason string) {
	c.writeMu.Lock()
	if c.closed.Swap(true) {
		c.writeMu.Unlock()
		return
	}
	if len(payload) > 0 {
		writeCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
		_ = c.conn.Write(writeCtx, websocket.MessageText, payload)
		cancel()
	}
	c.writeMu.Unlock()

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = c.conn.Close(code, reason)
	}()
	select {
	case <-closed:
	case <-time.After(300 * time.Millisecond):
	case <-ctx.Done():
	}
}

func (c *wsClient) closeNormal() {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Swap(true) {
		return
	}
	_ = c.conn.Close(websocket.StatusNormalClosure, "connection closed")
}

// WSHub manages active Option A Control Plane WebSocket clients and status broadcasts.
type WSHub struct {
	domain            string
	heartbeatInterval time.Duration
	trustedProxies    *tunnel.TrustedProxies
	publicURL         string

	mu            sync.Mutex
	clients       map[*wsClient]struct{}
	shuttingDown  bool
	stopHeartbeat chan struct{}
	stopOnce      sync.Once
}

// NewWSHub creates a Control Plane WebSocket hub emitting host_status events.
func NewWSHub(domain string, heartbeatInterval time.Duration) *WSHub {
	if heartbeatInterval <= 0 {
		heartbeatInterval = 15 * time.Second
	}
	return &WSHub{
		domain:            domain,
		heartbeatInterval: heartbeatInterval,
		clients:           make(map[*wsClient]struct{}),
		stopHeartbeat:     make(chan struct{}),
	}
}

// ConfigureOriginPolicy configures trusted proxies and active PublicURL for strict WebSocket Origin validation.
func (h *WSHub) ConfigureOriginPolicy(trusted *tunnel.TrustedProxies, publicURL string) {
	h.mu.Lock()
	h.trustedProxies = trusted
	h.publicURL = strings.TrimSpace(publicURL)
	h.mu.Unlock()
}

// HandleWS upgrades HTTP clients to /api/v1/ws after validating Origin and emits heartbeats.
func (h *WSHub) HandleWS(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	trusted := h.trustedProxies
	pubURL := h.publicURL
	h.mu.Unlock()

	if !IsAllowedWSOrigin(r, trusted, pubURL) {
		writeError(w, http.StatusForbidden, "origin_not_allowed", "websocket origin is not allowed")
		return
	}

	// Origin has been explicitly validated against Host + TrustedProxies + PublicURL above.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}

	var sessionID string
	if sess, ok := SessionFromContext(r.Context()); ok {
		sessionID = sess.ID
	}
	client := &wsClient{conn: conn, sessionID: sessionID}

	h.mu.Lock()
	if h.shuttingDown {
		h.mu.Unlock()
		payload := h.marshalStatus("shutting_down")
		writeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		client.closeWithNotice(writeCtx, payload, websocket.StatusGoingAway, "host shutting down")
		cancel()
		return
	}
	h.clients[client] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.unregister(client)
		client.closeNormal()
	}()

	initCtx, cancelInit := context.WithTimeout(r.Context(), 5*time.Second)
	err = client.writeText(initCtx, h.marshalStatus("online"))
	cancelInit()
	if err != nil {
		return
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			if _, _, readErr := conn.Read(r.Context()); readErr != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(h.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-readDone:
			return
		case <-r.Context().Done():
			return
		case <-h.stopHeartbeat:
			select {
			case <-readDone:
			case <-time.After(2 * time.Second):
			}
			return
		case <-ticker.C:
			beatCtx, cancelBeat := context.WithTimeout(r.Context(), 5*time.Second)
			beatErr := client.writeText(beatCtx, h.marshalStatus("online"))
			cancelBeat()
			if beatErr != nil {
				return
			}
		}
	}
}

// DisconnectSession immediately closes all active WebSocket connections belonging to sessionID.
func (h *WSHub) DisconnectSession(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	h.mu.Lock()
	var targets []*wsClient
	for c := range h.clients {
		if c.sessionID == sessionID {
			targets = append(targets, c)
			delete(h.clients, c)
		}
	}
	h.mu.Unlock()

	if len(targets) == 0 {
		return
	}

	payload, _ := json.Marshal(SessionRevokedEvent{
		Type:      "session_revoked",
		Reason:    "session revoked",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(len(targets))
	for _, c := range targets {
		go func(cl *wsClient) {
			defer wg.Done()
			cl.closeWithNotice(ctx, payload, websocket.StatusPolicyViolation, "session revoked")
		}(c)
	}
	wg.Wait()
}

// ActiveConnections returns the number of currently connected WebSocket clients.
func (h *WSHub) ActiveConnections() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// SetDomain updates the workspace domain emitted in subsequent WebSocket events.
func (h *WSHub) SetDomain(domain string) {
	h.mu.Lock()
	h.domain = domain
	h.mu.Unlock()
}

// Domain returns the current workspace domain.
func (h *WSHub) Domain() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.domain
}

// BroadcastCatalogUpdated sends a catalog_updated event to all connected WebSocket clients.
func (h *WSHub) BroadcastCatalogUpdated() {
	h.mu.Lock()
	if h.shuttingDown || len(h.clients) == 0 {
		h.mu.Unlock()
		return
	}
	domain := h.domain
	snapshot := make([]*wsClient, 0, len(h.clients))
	for c := range h.clients {
		snapshot = append(snapshot, c)
	}
	h.mu.Unlock()

	payload, err := json.Marshal(CatalogUpdatedEvent{
		Type:      "catalog_updated",
		Domain:    domain,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	var wg sync.WaitGroup
	wg.Add(len(snapshot))
	for _, c := range snapshot {
		go func(cl *wsClient) {
			defer wg.Done()
			_ = cl.writeText(ctx, payload)
		}(c)
	}
	wg.Wait()
	cancel()
}

// Shutdown broadcasts a shutting_down host_status event to all connected clients and closes them cleanly.
func (h *WSHub) Shutdown(ctx context.Context) {
	h.mu.Lock()
	h.shuttingDown = true
	snapshot := make([]*wsClient, 0, len(h.clients))
	for c := range h.clients {
		snapshot = append(snapshot, c)
	}
	h.clients = make(map[*wsClient]struct{})
	h.mu.Unlock()

	h.stopOnce.Do(func() {
		close(h.stopHeartbeat)
	})

	if len(snapshot) == 0 {
		return
	}

	payload := h.marshalStatus("shutting_down")
	var wg sync.WaitGroup
	wg.Add(len(snapshot))
	for _, c := range snapshot {
		go func(cl *wsClient) {
			defer wg.Done()
			cl.closeWithNotice(ctx, payload, websocket.StatusGoingAway, "host shutting down")
		}(c)
	}
	wg.Wait()
}

func (h *WSHub) unregister(c *wsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

func (h *WSHub) marshalStatus(status string) []byte {
	domain := h.Domain()
	evt := HostStatusEvent{
		Type:      "host_status",
		Status:    status,
		Domain:    domain,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.Marshal(evt)
	if err != nil {
		return []byte(`{"type":"host_status","status":"` + status + `"}`)
	}
	return data
}

// IsAllowedWSOrigin enforces same-origin WebSocket upgrades against the active Host header
// (honoring X-Forwarded-Host only from TrustedProxies) and configured PublicURL.
func IsAllowedWSOrigin(r *http.Request, trusted *tunnel.TrustedProxies, publicURL string) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Non-browser WebSocket clients omit Origin; browser cross-site requests always send Origin.
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}

	originHost := normalizeHostPort(scheme, u.Host)

	effectiveHost := strings.TrimSpace(r.Host)
	if trusted != nil {
		effectiveHost = trusted.EffectiveHost(r)
	}
	if effectiveHost != "" {
		reqScheme := "http"
		if r.TLS != nil || (trusted != nil && trusted.IsHTTPS(r)) {
			reqScheme = "https"
		}
		if strings.EqualFold(originHost, normalizeHostPort(reqScheme, effectiveHost)) {
			return true
		}
		// Allow direct Host match when reverse proxy terminates TLS without setting X-Forwarded-Proto.
		if strings.EqualFold(originHost, normalizeHostPort(scheme, effectiveHost)) && scheme == "https" {
			return true
		}
	}

	if strings.TrimSpace(publicURL) != "" {
		if pub, parseErr := url.Parse(strings.TrimSpace(publicURL)); parseErr == nil && pub.Host != "" {
			pubScheme := strings.ToLower(pub.Scheme)
			if pubScheme == scheme && strings.EqualFold(originHost, normalizeHostPort(pubScheme, pub.Host)) {
				return true
			}
		}
	}

	return false
}

func normalizeHostPort(scheme, hostport string) string {
	hostport = strings.ToLower(strings.TrimSpace(hostport))
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}
