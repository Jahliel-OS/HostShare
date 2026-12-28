package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hostshare/internal/auth"
	"hostshare/internal/autostart"
	"hostshare/internal/catalog"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
	"hostshare/internal/transport"
	"hostshare/internal/tunnel"
)

type securityTestEnv struct {
	t        *testing.T
	tmpDir   string
	shareDir string
	store    *store.Store
	authSvc  *auth.Service
	hostCtrl *HostController
	adminSrv *AdminServer
	adminURL string
	client   *http.Client
}

func newSecurityTestEnv(t *testing.T, authCfg auth.Config, trustedProxies []string) *securityTestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	shareDir := filepath.Join(tmp, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir shareDir: %v", err)
	}

	// Create 256 KiB binary movie file + unsafe non-media files (.html, .svg, .js).
	movieData := make([]byte, 256*1024)
	for i := range movieData {
		movieData[i] = byte((i*29 + 13) & 0xff)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "eva_movie.mp4"), movieData, 0o644); err != nil {
		t.Fatalf("write movie: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "evil.html"), []byte("<html><script>alert(1)</script></html>"), 0o644); err != nil {
		t.Fatalf("write html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "vector.svg"), []byte("<svg onload='alert(1)'></svg>"), 0o644); err != nil {
		t.Fatalf("write svg: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "script.js"), []byte("alert(1)"), 0o644); err != nil {
		t.Fatalf("write js: %v", err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "m4.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	authSvc, err := auth.NewService(ctx, st, authCfg)
	if err != nil {
		_ = st.Close()
		t.Fatalf("auth.NewService: %v", err)
	}
	thumbSvc, err := thumbs.NewService(filepath.Join(tmp, "thumbs"), "", 2)
	if err != nil {
		_ = st.Close()
		t.Fatalf("thumbs: %v", err)
	}
	indexer := catalog.NewIndexer(st, false)
	if _, err := indexer.RegisterAndScan(ctx, []string{shareDir}); err != nil {
		_ = st.Close()
		t.Fatalf("RegisterAndScan: %v", err)
	}

	if trustedProxies == nil {
		trustedProxies = []string{"127.0.0.1/32"}
	}
	tp, err := tunnel.ParseTrustedProxies(trustedProxies)
	if err != nil {
		_ = st.Close()
		t.Fatalf("ParseTrustedProxies: %v", err)
	}

	trCfg := transport.Config{
		Mode:           transport.ModeDirect,
		BindAddr:       "127.0.0.1:0",
		TrustedProxies: trustedProxies,
		TSNetHostname:  "nerv-hq",
		TSNetStateDir:  filepath.Join(tmp, "tsnet"),
	}
	hostCtrl := NewHostController(HostControllerConfig{
		ListenAddr:        "127.0.0.1:0",
		Domain:            "nerv-hq",
		HeartbeatInterval: 200 * time.Millisecond,
		TrustedProxies:    tp,
		TransportConfig:   &trCfg,
		Limiter:           NewTransferLimiter(0, 0),
		Auth:              authSvc,
	}, st, thumbSvc)

	if err := hostCtrl.ComeOnline(ctx); err != nil {
		_ = st.Close()
		t.Fatalf("ComeOnline: %v", err)
	}

	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = hostCtrl.GoOffline(ctx)
		_ = st.Close()
		t.Fatalf("listen admin: %v", err)
	}
	adminSrv, err := NewAdminServer(AdminServerConfig{
		ListenAddr: adminLn.Addr().String(),
		Auth:       authSvc,
	}, st, indexer, nil, hostCtrl, autostart.NewMemoryManager(false))
	if err != nil {
		_ = adminLn.Close()
		_ = hostCtrl.GoOffline(ctx)
		_ = st.Close()
		t.Fatalf("NewAdminServer: %v", err)
	}
	go func() {
		_ = adminSrv.Serve(adminLn)
	}()

	env := &securityTestEnv{
		t:        t,
		tmpDir:   tmp,
		shareDir: shareDir,
		store:    st,
		authSvc:  authSvc,
		hostCtrl: hostCtrl,
		adminSrv: adminSrv,
		adminURL: "http://" + adminLn.Addr().String(),
		client:   &http.Client{Timeout: 5 * time.Second},
	}

	t.Cleanup(func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = env.hostCtrl.GoOffline(shCtx)
		_ = env.adminSrv.Shutdown(shCtx)
		_ = env.store.Close()
	})
	return env
}

func newJarClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func TestDynamicCodeRotationPreservesActiveResumedDownload(t *testing.T) {
	env := newSecurityTestEnv(t, auth.Config{
		InitialMode:           auth.ModeDynamic,
		InitialDynamicTTL:     15 * time.Minute,
		OverrideModeFromCLI:   true,
		OverrideDynamicTTLCLI: true,
	}, nil)

	// Unauthenticated request must return 401.
	unauthResp, err := env.client.Get(env.hostCtrl.PublicURL() + "/api/v1/files")
	if err != nil {
		t.Fatalf("unauth GET files: %v", err)
	}
	_, _ = io.Copy(io.Discard, unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/v1/files = %d, want 401", unauthResp.StatusCode)
	}

	// Fetch initial dynamic code from isolated 127.0.0.1 Admin API.
	authResp, err := env.client.Get(env.adminURL + "/admin/api/v1/auth")
	if err != nil {
		t.Fatalf("GET admin auth: %v", err)
	}
	var adminAuth AdminAuthDTO
	if err := json.NewDecoder(authResp.Body).Decode(&adminAuth); err != nil {
		t.Fatalf("decode admin auth: %v", err)
	}
	_ = authResp.Body.Close()
	code1 := adminAuth.DynamicCode
	if code1 == "" {
		t.Fatalf("expected non-empty initial dynamic code")
	}

	// Client A logs in with code #1.
	clientA := newJarClient(t)
	loginBody, _ := json.Marshal(map[string]string{"username": "alex", "password": code1})
	loginResp, err := clientA.Post(env.hostCtrl.PublicURL()+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("clientA login: %v", err)
	}
	var loginDTO LoginResponseDTO
	if err := json.NewDecoder(loginResp.Body).Decode(&loginDTO); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK || loginDTO.Username != "alex" || loginDTO.Domain != "nerv-hq" || loginDTO.SessionID == "" {
		t.Fatalf("unexpected login response: status=%d dto=%+v", loginResp.StatusCode, loginDTO)
	}

	// Verify cookie flags: HttpOnly=true, SameSite=Lax.
	foundCookie := false
	for _, c := range loginResp.Cookies() {
		if c.Name == auth.CookieName {
			foundCookie = true
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie flags invalid: HttpOnly=%v SameSite=%v", c.HttpOnly, c.SameSite)
			}
		}
	}
	if !foundCookie {
		t.Fatalf("session cookie %q missing from login response", auth.CookieName)
	}

	// List files as Client A and locate eva_movie.mp4.
	filesResp, err := clientA.Get(env.hostCtrl.PublicURL() + "/api/v1/files")
	if err != nil {
		t.Fatalf("clientA GET files: %v", err)
	}
	var files []FileItemDTO
	if err := json.NewDecoder(filesResp.Body).Decode(&files); err != nil {
		t.Fatalf("decode files: %v", err)
	}
	_ = filesResp.Body.Close()

	var movie FileItemDTO
	for _, f := range files {
		if f.Name == "eva_movie.mp4" {
			movie = f
			break
		}
	}
	if movie.ID == "" {
		t.Fatalf("eva_movie.mp4 not found in catalog")
	}

	// Client A downloads first half (0..131071) via Range + If-Range.
	contentURL := env.hostCtrl.PublicURL() + "/api/v1/files/" + movie.ID + "/content"
	req1, _ := http.NewRequest(http.MethodGet, contentURL, nil)
	req1.Header.Set("Range", "bytes=0-131071")
	req1.Header.Set("If-Range", movie.ETag)
	part1Resp, err := clientA.Do(req1)
	if err != nil {
		t.Fatalf("part1 range: %v", err)
	}
	part1, _ := io.ReadAll(part1Resp.Body)
	_ = part1Resp.Body.Close()
	if part1Resp.StatusCode != http.StatusPartialContent || len(part1) != 131072 {
		t.Fatalf("part1 status=%d len=%d, want 206 + 131072", part1Resp.StatusCode, len(part1))
	}

	// Admin rotates dynamic access code mid-download!
	rotResp, err := env.client.Post(env.adminURL+"/admin/api/v1/auth/rotate", "application/json", nil)
	if err != nil {
		t.Fatalf("POST rotate: %v", err)
	}
	var rotatedAuth AdminAuthDTO
	if err := json.NewDecoder(rotResp.Body).Decode(&rotatedAuth); err != nil {
		t.Fatalf("decode rotated auth: %v", err)
	}
	_ = rotResp.Body.Close()
	code2 := rotatedAuth.DynamicCode
	if code2 == "" || code2 == code1 {
		t.Fatalf("expected rotated code != code1, got %q", code2)
	}

	// New Client B with OLD code #1 MUST be rejected (401).
	clientB := newJarClient(t)
	badBody, _ := json.Marshal(map[string]string{"username": "rei", "password": code1})
	badResp, err := clientB.Post(env.hostCtrl.PublicURL()+"/api/v1/auth/login", "application/json", bytes.NewReader(badBody))
	if err != nil {
		t.Fatalf("clientB login old code: %v", err)
	}
	_, _ = io.Copy(io.Discard, badResp.Body)
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old dynamic code status=%d, want 401", badResp.StatusCode)
	}

	// New Client B with NEW code #2 MUST succeed (200).
	goodBody, _ := json.Marshal(map[string]string{"username": "rei", "password": code2})
	goodResp, err := clientB.Post(env.hostCtrl.PublicURL()+"/api/v1/auth/login", "application/json", bytes.NewReader(goodBody))
	if err != nil {
		t.Fatalf("clientB login new code: %v", err)
	}
	_, _ = io.Copy(io.Discard, goodResp.Body)
	_ = goodResp.Body.Close()
	if goodResp.StatusCode != http.StatusOK {
		t.Fatalf("new dynamic code status=%d, want 200", goodResp.StatusCode)
	}

	// Client A resumes second half (131072..262143) uninterrupted on its existing session!
	req2, _ := http.NewRequest(http.MethodGet, contentURL, nil)
	req2.Header.Set("Range", "bytes=131072-262143")
	req2.Header.Set("If-Range", movie.ETag)
	part2Resp, err := clientA.Do(req2)
	if err != nil {
		t.Fatalf("part2 resumed range: %v", err)
	}
	part2, _ := io.ReadAll(part2Resp.Body)
	_ = part2Resp.Body.Close()
	if part2Resp.StatusCode != http.StatusPartialContent || len(part2) != 131072 {
		t.Fatalf("part2 resumed after rotation failed: status=%d len=%d", part2Resp.StatusCode, len(part2))
	}

	// Verify full SHA-256 parity against file on disk.
	diskBytes, _ := os.ReadFile(filepath.Join(env.shareDir, "eva_movie.mp4"))
	combined := append(part1, part2...)
	wantSum := sha256.Sum256(diskBytes)
	gotSum := sha256.Sum256(combined)
	if hex.EncodeToString(gotSum[:]) != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("SHA-256 mismatch after dynamic rotation resumed download")
	}
}

func TestSessionRevocationImmediatelyBlocksHTTPAndKicksWS(t *testing.T) {
	env := newSecurityTestEnv(t, auth.Config{
		InitialMode:           auth.ModeStatic,
		InitialStaticPassword: "top-secret-password",
		OverrideModeFromCLI:   true,
		OverrideStaticFromCLI: true,
	}, nil)

	client := newJarClient(t)
	body, _ := json.Marshal(map[string]string{"username": "misato", "password": "top-secret-password"})
	resp, err := client.Post(env.hostCtrl.PublicURL()+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	var loginDTO LoginResponseDTO
	if err := json.NewDecoder(resp.Body).Decode(&loginDTO); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	_ = resp.Body.Close()

	var rawCookie string
	for _, c := range resp.Cookies() {
		if c.Name == auth.CookieName {
			rawCookie = c.String()
		}
	}

	// Open authenticated WebSocket with matching Origin header.
	wsURL := "ws" + env.hostCtrl.PublicURL()[len("http"):] + "/api/v1/ws"
	wsCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Cookie": {rawCookie},
			"Origin": {env.hostCtrl.PublicURL()},
		},
	})
	if err != nil {
		t.Fatalf("dial authenticated ws: %v", err)
	}
	defer conn.CloseNow()

	// Read initial online heartbeat.
	if _, _, err := conn.Read(wsCtx); err != nil {
		t.Fatalf("read initial ws frame: %v", err)
	}

	// Confirm session appears in GET /admin/api/v1/sessions.
	sessResp, err := env.client.Get(env.adminURL + "/admin/api/v1/sessions")
	if err != nil {
		t.Fatalf("GET sessions: %v", err)
	}
	var sessions []AdminSessionDTO
	if err := json.NewDecoder(sessResp.Body).Decode(&sessions); err != nil {
		t.Fatalf("decode sessions: %v", err)
	}
	_ = sessResp.Body.Close()
	if len(sessions) != 1 || sessions[0].ID != loginDTO.SessionID {
		t.Fatalf("expected 1 active session %q, got %+v", loginDTO.SessionID, sessions)
	}

	// Revoke session via DELETE /admin/api/v1/sessions/{id}.
	delReq, _ := http.NewRequest(http.MethodDelete, env.adminURL+"/admin/api/v1/sessions/"+loginDTO.SessionID, nil)
	delResp, err := env.client.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE session: %v", err)
	}
	_, _ = io.Copy(io.Discard, delResp.Body)
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE session status=%d, want 200", delResp.StatusCode)
	}

	// Active WebSocket must receive session_revoked and close immediately!
	sawRevoked := false
	for {
		_, data, readErr := conn.Read(wsCtx)
		if readErr != nil {
			break
		}
		if bytes.Contains(data, []byte(`"session_revoked"`)) {
			sawRevoked = true
		}
	}
	if !sawRevoked {
		t.Fatalf("expected session_revoked WS event before disconnect")
	}

	// Subsequent file API and WS dial attempts MUST fail with 401 Unauthorized.
	filesResp, err := client.Get(env.hostCtrl.PublicURL() + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET files after revoke: %v", err)
	}
	_, _ = io.Copy(io.Discard, filesResp.Body)
	_ = filesResp.Body.Close()
	if filesResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/files after revoke = %d, want 401", filesResp.StatusCode)
	}

	_, wsResp, wsErr := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Cookie": {rawCookie},
			"Origin": {env.hostCtrl.PublicURL()},
		},
	})
	if wsErr == nil || wsResp == nil || wsResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on WS dial after session revoke, got err=%v resp=%v", wsErr, wsResp)
	}
}

func TestTrustedProxiesSpoofProtectionAndWSOriginValidation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "proxy.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	authSvc, err := auth.NewService(ctx, st, auth.Config{
		InitialMode:           auth.ModeStatic,
		InitialStaticPassword: "secret-pass",
		OverrideModeFromCLI:   true,
		OverrideStaticFromCLI: true,
		LoginRateLimit: auth.LoginRateLimitConfig{
			MaxFreeAttempts: 2,
			BaseLockout:     30 * time.Second,
			MaxLockout:      60 * time.Second,
		},
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	// Default TrustedProxies = 127.0.0.1/32.
	tp, err := tunnel.ParseTrustedProxies([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatalf("ParseTrustedProxies: %v", err)
	}
	srv := NewServer(ServerConfig{
		Domain:         "nerv-hq",
		TrustedProxies: tp,
		PublicURL:      "https://media.example.com",
		Auth:           authSvc,
	}, st, nil)

	// 1. Untrusted peer spoofing X-Forwarded-For + X-Forwarded-Proto MUST be ignored.
	untrustedReq1 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"mallory","password":"wrong"}`))
	untrustedReq1.RemoteAddr = "203.0.113.50:44321"
	untrustedReq1.Header.Set("X-Forwarded-For", "198.51.100.1")
	untrustedReq1.Header.Set("X-Forwarded-Proto", "https")
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, untrustedReq1)
	if rec1.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted bad login 1 = %d, want 401", rec1.Code)
	}

	// Second attempt from same real IP with DIFFERENT spoofed X-Forwarded-For MUST still trigger lockout!
	untrustedReq2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"mallory","password":"wrong"}`))
	untrustedReq2.RemoteAddr = "203.0.113.50:44322"
	untrustedReq2.Header.Set("X-Forwarded-For", "198.51.100.2")
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, untrustedReq2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted bad login 2 = %d, want 401", rec2.Code)
	}

	untrustedReq3 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"mallory","password":"secret-pass"}`))
	untrustedReq3.RemoteAddr = "203.0.113.50:44323"
	untrustedReq3.Header.Set("X-Forwarded-For", "198.51.100.3")
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, untrustedReq3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed XFF bypassed rate limit! status=%d, want 429", rec3.Code)
	}

	// Untrusted peer claiming X-Forwarded-Proto: https MUST NOT get Secure cookie.
	untrustedValid := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"bob","password":"secret-pass"}`))
	untrustedValid.RemoteAddr = "203.0.113.99:55555"
	untrustedValid.Header.Set("X-Forwarded-Proto", "https")
	recValid := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recValid, untrustedValid)
	if recValid.Code != http.StatusOK {
		t.Fatalf("untrusted valid login = %d, want 200", recValid.Code)
	}
	for _, c := range recValid.Result().Cookies() {
		if c.Name == auth.CookieName && c.Secure {
			t.Fatalf("untrusted X-Forwarded-Proto: https must NOT set Secure cookie")
		}
	}

	// 2. Trusted proxy (127.0.0.1) X-Forwarded-For + X-Forwarded-Proto: https IS respected.
	trustedReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"alice","password":"secret-pass"}`))
	trustedReq.RemoteAddr = "127.0.0.1:50000"
	trustedReq.Header.Set("X-Forwarded-For", "198.51.100.42")
	trustedReq.Header.Set("X-Forwarded-Proto", "https")
	recTrusted := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recTrusted, trustedReq)
	if recTrusted.Code != http.StatusOK {
		t.Fatalf("trusted login = %d, want 200", recTrusted.Code)
	}
	var sessionCookie *http.Cookie
	for _, c := range recTrusted.Result().Cookies() {
		if c.Name == auth.CookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.Secure {
		t.Fatalf("expected Secure=true cookie from trusted proxy with X-Forwarded-Proto: https")
	}

	// Confirm audit log captured forwarded client IP 198.51.100.42 for alice and real peer 203.0.113.50 for mallory.
	logs, err := st.ListAuditLogs(ctx, 20)
	if err != nil {
		t.Fatalf("ListAuditLogs: %v", err)
	}
	foundAliceForwarded := false
	foundMalloryRealIP := false
	for _, entry := range logs {
		if entry.Username == "alice" && entry.ClientIP == "198.51.100.42" {
			foundAliceForwarded = true
		}
		if entry.Username == "mallory" && entry.ClientIP == "203.0.113.50" {
			foundMalloryRealIP = true
		}
		if entry.Username == "mallory" && strings.HasPrefix(entry.ClientIP, "198.51.100.") {
			t.Fatalf("audit log accepted spoofed X-Forwarded-For from untrusted peer: %+v", entry)
		}
	}
	if !foundAliceForwarded || !foundMalloryRealIP {
		t.Fatalf("missing expected audit IP attribution: alice=%v mallory=%v", foundAliceForwarded, foundMalloryRealIP)
	}

	// 3. WebSocket Origin validation: evil origin rejected (403); matching Host/PublicURL allowed.
	evilWS := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
	evilWS.Host = "127.0.0.1:8080"
	evilWS.RemoteAddr = "127.0.0.1:50001"
	evilWS.Header.Set("Origin", "https://evil.attacker.test")
	evilWS.AddCookie(sessionCookie)
	recEvil := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recEvil, evilWS)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("mismatched WS Origin status=%d, want 403", recEvil.Code)
	}

	goodHostReq := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
	goodHostReq.Host = "127.0.0.1:8080"
	goodHostReq.Header.Set("Origin", "http://127.0.0.1:8080")
	if !IsAllowedWSOrigin(goodHostReq, tp, "https://media.example.com") {
		t.Fatalf("expected matching Host origin to be allowed")
	}

	goodPubReq := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
	goodPubReq.Host = "127.0.0.1:8080"
	goodPubReq.Header.Set("Origin", "https://media.example.com")
	if !IsAllowedWSOrigin(goodPubReq, tp, "https://media.example.com") {
		t.Fatalf("expected matching PublicURL origin to be allowed")
	}

	downgradedPubReq := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
	downgradedPubReq.Host = "127.0.0.1:8080"
	downgradedPubReq.Header.Set("Origin", "http://media.example.com")
	if IsAllowedWSOrigin(downgradedPubReq, tp, "https://media.example.com") {
		t.Fatalf("expected scheme-downgraded PublicURL origin to be rejected")
	}
}

func TestHardeningNonMediaAttachmentsEscapedRequestsRateLimitAndAdminIsolation(t *testing.T) {
	env := newSecurityTestEnv(t, auth.Config{
		InitialMode:           auth.ModeOpen,
		OverrideModeFromCLI:   true,
		RequestLimitPerWindow: 2,
		RequestLimitWindow:    time.Minute,
	}, nil)

	// 1. Admin M4 security/transport endpoints MUST 404 on external client listener.
	for _, path := range []string{
		"/admin/api/v1/auth",
		"/admin/api/v1/sessions",
		"/admin/api/v1/audit",
		"/admin/api/v1/transport",
	} {
		r, err := env.client.Get(env.hostCtrl.PublicURL() + path)
		if err != nil {
			t.Fatalf("GET external %s: %v", path, err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("external listener exposed %s with status %d, want 404", path, r.StatusCode)
		}
	}

	// 2. Open-mode login with username only (no password).
	client := newJarClient(t)
	loginResp, err := client.Post(
		env.hostCtrl.PublicURL()+"/api/v1/auth/login",
		"application/json",
		strings.NewReader(`{"username":"kaworu"}`),
	)
	if err != nil {
		t.Fatalf("open login: %v", err)
	}
	_, _ = io.Copy(io.Discard, loginResp.Body)
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("open login status=%d, want 200", loginResp.StatusCode)
	}

	// 3. Non-media files (.html, .svg, .js) MUST return Content-Disposition: attachment + nosniff.
	filesResp, err := client.Get(env.hostCtrl.PublicURL() + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET files: %v", err)
	}
	var files []FileItemDTO
	if err := json.NewDecoder(filesResp.Body).Decode(&files); err != nil {
		t.Fatalf("decode files: %v", err)
	}
	_ = filesResp.Body.Close()

	checked := 0
	for _, f := range files {
		if f.Name == "evil.html" || f.Name == "vector.svg" || f.Name == "script.js" {
			checked++
			r, err := client.Get(env.hostCtrl.PublicURL() + "/api/v1/files/" + f.ID + "/content")
			if err != nil {
				t.Fatalf("GET %s: %v", f.Name, err)
			}
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			if !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") {
				t.Fatalf("%s Content-Disposition=%q, want attachment", f.Name, r.Header.Get("Content-Disposition"))
			}
			if r.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("%s missing nosniff header", f.Name)
			}
		}
	}
	if checked != 3 {
		t.Fatalf("expected to check .html, .svg, and .js files; checked %d", checked)
	}

	// 4. 1-way requests HTML-escape payloads, bind session username, and enforce per-user rate limit.
	reqResp1, err := client.Post(
		env.hostCtrl.PublicURL()+"/api/v1/requests",
		"application/json",
		strings.NewReader(`{"client_name":"spoofed-name","message":"<script>alert(1)</script> please"}`),
	)
	if err != nil {
		t.Fatalf("POST request 1: %v", err)
	}
	var dto1 FileRequestDTO
	if err := json.NewDecoder(reqResp1.Body).Decode(&dto1); err != nil {
		t.Fatalf("decode req1: %v", err)
	}
	_ = reqResp1.Body.Close()
	if reqResp1.StatusCode != http.StatusCreated {
		t.Fatalf("req1 status=%d, want 201", reqResp1.StatusCode)
	}
	if dto1.ClientName != "kaworu" {
		t.Fatalf("request client_name=%q, want authenticated username kaworu", dto1.ClientName)
	}
	if strings.Contains(dto1.Message, "<script>") || !strings.Contains(dto1.Message, "&lt;script&gt;") {
		t.Fatalf("request message not HTML-escaped: %q", dto1.Message)
	}

	// Second request within limit succeeds; third triggers 429 Too Many Requests.
	for i := 2; i <= 3; i++ {
		r, err := client.Post(
			env.hostCtrl.PublicURL()+"/api/v1/requests",
			"application/json",
			strings.NewReader(fmt.Sprintf(`{"message":"request number %d"}`, i)),
		)
		if err != nil {
			t.Fatalf("POST request %d: %v", i, err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		want := http.StatusCreated
		if i == 3 {
			want = http.StatusTooManyRequests
		}
		if r.StatusCode != want {
			t.Fatalf("request %d status=%d, want %d", i, r.StatusCode, want)
		}
	}

	// 5. Audit log on isolated Admin listener recorded login_success & download events.
	auditResp, err := env.client.Get(env.adminURL + "/admin/api/v1/audit")
	if err != nil {
		t.Fatalf("GET admin audit: %v", err)
	}
	var auditLogs []AuditLogDTO
	if err := json.NewDecoder(auditResp.Body).Decode(&auditLogs); err != nil {
		t.Fatalf("decode audit logs: %v", err)
	}
	_ = auditResp.Body.Close()
	hasLogin, hasDownload := false, false
	for _, a := range auditLogs {
		if a.EventType == "login_success" && a.Username == "kaworu" {
			hasLogin = true
		}
		if a.EventType == "download" && a.Username == "kaworu" {
			hasDownload = true
		}
	}
	if !hasLogin || !hasDownload {
		t.Fatalf("expected login_success and download in audit logs, got %+v", auditLogs)
	}
}
