package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
)

const (
	ModeOpen    = "open"
	ModeStatic  = "static"
	ModeDynamic = "dynamic"

	CookieName        = "hostshare_session"
	DefaultSessionTTL = 24 * time.Hour
	DefaultDynamicTTL = 1 * time.Hour

	SettingKeyAuthMode       = "auth_mode"
	SettingKeyStaticHash     = "auth_static_hash"
	SettingKeyDynamicTTLSecs = "auth_dynamic_ttl_seconds"
	SettingKeyCookieSecret   = "auth_cookie_secret"

	minDynamicTTL = 1 * time.Minute
	maxDynamicTTL = 7 * 24 * time.Hour
	maxUserRunes  = 64
)

var (
	ErrUnauthorized       = errors.New("unauthorized")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrRateLimited        = errors.New("rate limited")
	ErrInvalidMode        = errors.New("invalid auth mode")
	ErrPasswordRequired   = errors.New("static password required")
	ErrInvalidUsername    = errors.New("invalid username")
	ErrInvalidDynamicTTL  = errors.New("invalid dynamic ttl")
)

// RateLimitError wraps ErrRateLimited with a RetryAfter duration.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	secs := int(e.RetryAfter.Seconds())
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("too many failed login attempts; retry in %ds", secs)
}

func (e *RateLimitError) Unwrap() error {
	return ErrRateLimited
}

// Config configures the Milestone 4 authentication service.
type Config struct {
	InitialMode             string
	InitialStaticPassword   string
	InitialDynamicTTL       time.Duration
	SessionTTL              time.Duration
	LoginRateLimit          LoginRateLimitConfig
	RequestLimitPerWindow   int
	RequestLimitWindow      time.Duration
	Now                     func() time.Time
	OverrideModeFromCLI     bool
	OverrideStaticFromCLI   bool
	OverrideDynamicTTLCLI   bool
}

// AdminAuthState exposes Host auth settings to the localhost-only Admin API.
// Static password hashes or plaintext passwords are NEVER included.
type AdminAuthState struct {
	Mode              string    `json:"mode"`
	HasStaticPassword bool      `json:"has_static_password"`
	DynamicCode       string    `json:"dynamic_code,omitempty"`
	DynamicExpiresAt  time.Time `json:"-"`
	DynamicTTLSeconds int       `json:"dynamic_ttl_seconds"`
}

// UpdateConfigInput carries Host Admin changes to authentication mode & credentials.
type UpdateConfigInput struct {
	Mode              *string
	StaticPassword    *string
	DynamicTTLSeconds *int
}

// LoginResult is returned on successful client authentication.
type LoginResult struct {
	Session     store.SessionRecord
	CookieValue string
	Domain      string
}

// Service manages Host authentication modes, Argon2id verification, dynamic access codes,
// server-side SQLite sessions, rate limiting, and security audit logging.
type Service struct {
	store      *store.Store
	signingKey []byte
	sessionTTL time.Duration
	nowFn      func() time.Time

	loginLimiter   *LoginRateLimiter
	requestLimiter *RequestRateLimiter

	mu             sync.RWMutex
	mode           string
	staticHash     string
	dynamicCode    string
	dynamicTTL     time.Duration
	dynamicExpires time.Time
}

// NewService initializes the auth Service from SQLite persisted settings and optional CLI overrides.
func NewService(ctx context.Context, st *store.Store, cfg Config) (*Service, error) {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	sessionTTL := cfg.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = DefaultSessionTTL
	}

	saved, err := st.ListSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: load settings: %w", err)
	}

	signingKey, err := ensureSigningKey(ctx, st, saved[SettingKeyCookieSecret])
	if err != nil {
		return nil, err
	}

	mode := ModeOpen
	if v := strings.ToLower(strings.TrimSpace(saved[SettingKeyAuthMode])); isValidMode(v) {
		mode = v
	}
	if cfg.OverrideModeFromCLI && strings.TrimSpace(cfg.InitialMode) != "" {
		candidate := strings.ToLower(strings.TrimSpace(cfg.InitialMode))
		if !isValidMode(candidate) {
			return nil, fmt.Errorf("auth: mode %q: %w", cfg.InitialMode, ErrInvalidMode)
		}
		mode = candidate
	}

	staticHash := strings.TrimSpace(saved[SettingKeyStaticHash])
	if cfg.OverrideStaticFromCLI && cfg.InitialStaticPassword != "" {
		hashed, hashErr := HashPassword(cfg.InitialStaticPassword)
		if hashErr != nil {
			return nil, hashErr
		}
		staticHash = hashed
		if err := st.SetSetting(ctx, SettingKeyStaticHash, staticHash); err != nil {
			return nil, fmt.Errorf("auth: persist static hash: %w", err)
		}
	}

	dynamicTTL := DefaultDynamicTTL
	if raw := strings.TrimSpace(saved[SettingKeyDynamicTTLSecs]); raw != "" {
		if secs, parseErr := strconv.Atoi(raw); parseErr == nil {
			cand := time.Duration(secs) * time.Second
			if cand >= minDynamicTTL && cand <= maxDynamicTTL {
				dynamicTTL = cand
			}
		}
	}
	if cfg.OverrideDynamicTTLCLI && cfg.InitialDynamicTTL > 0 {
		if cfg.InitialDynamicTTL < minDynamicTTL || cfg.InitialDynamicTTL > maxDynamicTTL {
			return nil, fmt.Errorf("auth: dynamic ttl %v: %w", cfg.InitialDynamicTTL, ErrInvalidDynamicTTL)
		}
		dynamicTTL = cfg.InitialDynamicTTL
	}

	if mode == ModeStatic && staticHash == "" {
		return nil, fmt.Errorf("auth: static mode requires a password: %w", ErrPasswordRequired)
	}

	if err := st.SetSetting(ctx, SettingKeyAuthMode, mode); err != nil {
		return nil, fmt.Errorf("auth: persist mode: %w", err)
	}
	if err := st.SetSetting(ctx, SettingKeyDynamicTTLSecs, strconv.Itoa(int(dynamicTTL.Seconds()))); err != nil {
		return nil, fmt.Errorf("auth: persist dynamic ttl: %w", err)
	}

	svc := &Service{
		store:          st,
		signingKey:     signingKey,
		sessionTTL:     sessionTTL,
		nowFn:          nowFn,
		loginLimiter:   NewLoginRateLimiter(cfg.LoginRateLimit),
		requestLimiter: NewRequestRateLimiter(cfg.RequestLimitPerWindow, cfg.RequestLimitWindow),
		mode:           mode,
		staticHash:     staticHash,
		dynamicTTL:     dynamicTTL,
	}

	if mode == ModeDynamic {
		if err := svc.mintDynamicCodeLocked(nowFn()); err != nil {
			return nil, err
		}
	}
	return svc, nil
}

// Mode returns the currently active Host access mode ("open", "static", or "dynamic").
func (s *Service) Mode() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mode
}

// AdminState returns the current auth configuration for the localhost Admin Console,
// automatically rotating an expired dynamic code when needed.
func (s *Service) AdminState(ctx context.Context) (AdminAuthState, error) {
	s.mu.Lock()
	rotated := false
	if s.mode == ModeDynamic {
		var err error
		rotated, err = s.ensureFreshDynamicCodeLocked(s.nowFn())
		if err != nil {
			s.mu.Unlock()
			return AdminAuthState{}, err
		}
	}
	state := s.snapshotStateLocked()
	s.mu.Unlock()

	if rotated {
		s.RecordAudit(ctx, "auth_code_rotated", "host", "127.0.0.1", "", "Dynamic access code expired and rotated automatically")
	}
	return state, nil
}

// Configure updates auth mode, static Argon2id password, and/or dynamic TTL from the Admin Console.
func (s *Service) Configure(ctx context.Context, input UpdateConfigInput, actorIP string) (AdminAuthState, error) {
	var newHash string
	if input.StaticPassword != nil {
		pw := *input.StaticPassword
		if strings.TrimSpace(pw) == "" {
			return AdminAuthState{}, fmt.Errorf("auth: static password must not be empty: %w", ErrPasswordRequired)
		}
		hashed, err := HashPassword(pw)
		if err != nil {
			return AdminAuthState{}, err
		}
		newHash = hashed
	}

	s.mu.Lock()
	nextMode := s.mode
	if input.Mode != nil {
		cand := strings.ToLower(strings.TrimSpace(*input.Mode))
		if !isValidMode(cand) {
			s.mu.Unlock()
			return AdminAuthState{}, fmt.Errorf("auth: mode %q: %w", *input.Mode, ErrInvalidMode)
		}
		nextMode = cand
	}

	nextHash := s.staticHash
	if newHash != "" {
		nextHash = newHash
	}
	if nextMode == ModeStatic && nextHash == "" {
		s.mu.Unlock()
		return AdminAuthState{}, fmt.Errorf("auth: set a static password before enabling static mode: %w", ErrPasswordRequired)
	}

	nextTTL := s.dynamicTTL
	ttlChanged := false
	if input.DynamicTTLSeconds != nil {
		cand := time.Duration(*input.DynamicTTLSeconds) * time.Second
		if cand < minDynamicTTL || cand > maxDynamicTTL {
			s.mu.Unlock()
			return AdminAuthState{}, fmt.Errorf("auth: dynamic ttl must be between 1m and 7d: %w", ErrInvalidDynamicTTL)
		}
		if cand != nextTTL {
			nextTTL = cand
			ttlChanged = true
		}
	}

	if err := s.store.SetSetting(ctx, SettingKeyAuthMode, nextMode); err != nil {
		s.mu.Unlock()
		return AdminAuthState{}, fmt.Errorf("auth: save mode: %w", err)
	}
	if newHash != "" {
		if err := s.store.SetSetting(ctx, SettingKeyStaticHash, nextHash); err != nil {
			s.mu.Unlock()
			return AdminAuthState{}, fmt.Errorf("auth: save static hash: %w", err)
		}
	}
	if err := s.store.SetSetting(ctx, SettingKeyDynamicTTLSecs, strconv.Itoa(int(nextTTL.Seconds()))); err != nil {
		s.mu.Unlock()
		return AdminAuthState{}, fmt.Errorf("auth: save dynamic ttl: %w", err)
	}

	now := s.nowFn()
	wasDynamic := s.mode == ModeDynamic
	s.mode = nextMode
	s.staticHash = nextHash
	s.dynamicTTL = nextTTL

	if nextMode == ModeDynamic {
		if !wasDynamic || s.dynamicCode == "" || !now.Before(s.dynamicExpires) {
			if err := s.mintDynamicCodeLocked(now); err != nil {
				s.mu.Unlock()
				return AdminAuthState{}, err
			}
		} else if ttlChanged {
			s.dynamicExpires = now.Add(nextTTL)
		}
	}

	state := s.snapshotStateLocked()
	s.mu.Unlock()

	detail := fmt.Sprintf("Auth mode=%s dynamic_ttl=%ds", nextMode, int(nextTTL.Seconds()))
	if newHash != "" {
		detail += " (static password updated)"
	}
	s.RecordAudit(ctx, "auth_config_updated", "host", actorIP, "", detail)
	return state, nil
}

// RotateDynamicCode generates a new dynamic access code without affecting existing active sessions.
func (s *Service) RotateDynamicCode(ctx context.Context, actorIP string) (AdminAuthState, error) {
	s.mu.Lock()
	if err := s.mintDynamicCodeLocked(s.nowFn()); err != nil {
		s.mu.Unlock()
		return AdminAuthState{}, err
	}
	state := s.snapshotStateLocked()
	s.mu.Unlock()

	s.RecordAudit(ctx, "auth_code_rotated", "host", actorIP, "", "Dynamic access code rotated by Host admin (active sessions preserved)")
	return state, nil
}

// Login validates credentials according to the active Host auth mode, enforces per-IP rate limiting,
// persists a new SQLite session, and returns the signed session cookie value.
func (s *Service) Login(ctx context.Context, rawUsername, password, domain, clientIP, userAgent string) (LoginResult, error) {
	now := s.nowFn()
	username, ok := CleanUsername(rawUsername)
	if !ok {
		return LoginResult{}, ErrInvalidUsername
	}

	if allowed, retryAfter := s.loginLimiter.Check(clientIP, now); !allowed {
		s.RecordAudit(ctx, "login_rate_limited", username, clientIP, "", fmt.Sprintf("Locked out for %ds", maxInt(1, int(retryAfter.Seconds()))))
		return LoginResult{}, &RateLimitError{RetryAfter: retryAfter}
	}

	s.mu.Lock()
	mode := s.mode
	staticHash := s.staticHash
	var dynamicCode string
	rotated := false
	if mode == ModeDynamic {
		var rotErr error
		rotated, rotErr = s.ensureFreshDynamicCodeLocked(now)
		if rotErr != nil {
			s.mu.Unlock()
			return LoginResult{}, rotErr
		}
		dynamicCode = s.dynamicCode
	}
	s.mu.Unlock()

	if rotated {
		s.RecordAudit(ctx, "auth_code_rotated", "host", "127.0.0.1", "", "Dynamic access code expired and rotated automatically")
	}

	valid := false
	switch mode {
	case ModeOpen:
		valid = true
	case ModeStatic:
		if staticHash != "" && password != "" {
			match, err := VerifyPassword(password, staticHash)
			valid = err == nil && match
		}
	case ModeDynamic:
		valid = CompareAccessCodes(password, dynamicCode)
	}

	if !valid {
		locked, retryAfter := s.loginLimiter.RecordFailure(clientIP, now)
		detail := fmt.Sprintf("Invalid credentials for mode=%s", mode)
		if locked {
			detail += fmt.Sprintf(" (IP locked for %ds)", maxInt(1, int(retryAfter.Seconds())))
		}
		s.RecordAudit(ctx, "login_failed", username, clientIP, "", detail)
		return LoginResult{}, ErrInvalidCredentials
	}

	s.loginLimiter.RecordSuccess(clientIP)

	sessionID, err := catalog.NewUUID()
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: generate session id: %w", err)
	}
	rawToken, tokenHash, err := GenerateOpaqueToken()
	if err != nil {
		return LoginResult{}, err
	}

	ua := truncateString(strings.TrimSpace(userAgent), 200)
	rec, err := s.store.CreateSession(ctx, store.SessionRecord{
		ID:         sessionID,
		TokenHash:  tokenHash,
		Username:   username,
		ClientIP:   clientIP,
		UserAgent:  ua,
		CreatedAt:  now,
		ExpiresAt:  now.Add(s.sessionTTL),
		LastSeenAt: now,
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: persist session: %w", err)
	}

	s.RecordAudit(ctx, "login_success", username, clientIP, rec.ID, fmt.Sprintf("Authenticated via %s mode", mode))
	return LoginResult{
		Session:     rec,
		CookieValue: SignSessionCookie(s.signingKey, rawToken),
		Domain:      domain,
	}, nil
}

// AuthenticateRequest validates the signed session cookie against SQLite (checking revocation & expiry).
func (s *Service) AuthenticateRequest(ctx context.Context, r *http.Request, clientIP string) (store.SessionRecord, error) {
	cookie, err := r.Cookie(CookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return store.SessionRecord{}, ErrUnauthorized
	}

	_, tokenHash, ok := VerifySessionCookie(s.signingKey, cookie.Value)
	if !ok {
		return store.SessionRecord{}, ErrUnauthorized
	}

	rec, err := s.store.GetSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return store.SessionRecord{}, ErrUnauthorized
	}

	now := s.nowFn()
	if rec.RevokedAt != nil || !now.Before(rec.ExpiresAt) {
		return store.SessionRecord{}, ErrUnauthorized
	}

	if now.Sub(rec.LastSeenAt) >= 30*time.Second || (clientIP != "" && rec.ClientIP != clientIP) {
		_ = s.store.TouchSession(ctx, rec.ID, clientIP, now)
		rec.LastSeenAt = now
		if clientIP != "" {
			rec.ClientIP = clientIP
		}
	}
	return rec, nil
}

// Logout revokes the caller's session if authenticated and records an audit event.
func (s *Service) Logout(ctx context.Context, r *http.Request, clientIP string) (string, error) {
	sess, err := s.AuthenticateRequest(ctx, r, clientIP)
	if err != nil {
		return "", nil
	}
	if _, err := s.store.RevokeSession(ctx, sess.ID, s.nowFn()); err != nil {
		return "", fmt.Errorf("auth: logout revoke: %w", err)
	}
	s.RecordAudit(ctx, "logout", sess.Username, clientIP, sess.ID, "Client signed out")
	return sess.ID, nil
}

// RevokeSession immediately revokes a session by ID and logs an audit entry.
func (s *Service) RevokeSession(ctx context.Context, sessionID, actorIP string) (store.SessionRecord, error) {
	revoked, err := s.store.RevokeSession(ctx, sessionID, s.nowFn())
	if err != nil {
		return store.SessionRecord{}, err
	}
	s.RecordAudit(ctx, "session_revoked", revoked.Username, actorIP, revoked.ID, "Session revoked by Host admin")
	return revoked, nil
}

// ListActiveSessions lists all non-revoked, unexpired sessions.
func (s *Service) ListActiveSessions(ctx context.Context) ([]store.SessionRecord, error) {
	return s.store.ListActiveSessions(ctx, s.nowFn())
}

// ListAuditLogs fetches recent security/transfer audit entries.
func (s *Service) ListAuditLogs(ctx context.Context, limit int) ([]store.AuditLogRecord, error) {
	return s.store.ListAuditLogs(ctx, limit)
}

// RecordAudit writes an audit entry to SQLite.
func (s *Service) RecordAudit(ctx context.Context, eventType, username, clientIP, sessionID, detail string) {
	_, _ = s.store.InsertAuditLog(ctx, store.AuditLogRecord{
		EventType: eventType,
		Username:  username,
		ClientIP:  clientIP,
		SessionID: sessionID,
		Detail:    truncateString(detail, 300),
		CreatedAt: s.nowFn(),
	})
}

// AllowFileRequest enforces per-user rate limits on 1-way file request submissions.
func (s *Service) AllowFileRequest(username string) (bool, time.Duration) {
	return s.requestLimiter.Allow(strings.ToLower(strings.TrimSpace(username)), s.nowFn())
}

// BuildSessionCookie builds an HttpOnly, SameSite=Lax cookie with conditional Secure flag.
func BuildSessionCookie(cookieValue string, expiresAt time.Time, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    cookieValue,
		Path:     "/",
		Expires:  expiresAt.UTC(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	}
}

// BuildClearCookie clears the session cookie immediately.
func BuildClearCookie(secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	}
}

// CleanUsername sanitizes and validates a client username (1..64 printable runes).
func CleanUsername(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := false
	for _, r := range raw {
		if unicode.IsControl(r) {
			continue
		}
		if r == ' ' || r == '\t' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" || utf8.RuneCountInString(cleaned) > maxUserRunes {
		return "", false
	}
	return cleaned, true
}

func (s *Service) ensureFreshDynamicCodeLocked(now time.Time) (bool, error) {
	if s.dynamicCode != "" && now.Before(s.dynamicExpires) {
		return false, nil
	}
	if err := s.mintDynamicCodeLocked(now); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) mintDynamicCodeLocked(now time.Time) error {
	code, err := GenerateAccessCode()
	if err != nil {
		return err
	}
	s.dynamicCode = code
	s.dynamicExpires = now.Add(s.dynamicTTL)
	return nil
}

func (s *Service) snapshotStateLocked() AdminAuthState {
	st := AdminAuthState{
		Mode:              s.mode,
		HasStaticPassword: s.staticHash != "",
		DynamicTTLSeconds: int(s.dynamicTTL.Seconds()),
	}
	if s.mode == ModeDynamic {
		st.DynamicCode = s.dynamicCode
		st.DynamicExpiresAt = s.dynamicExpires
	}
	return st
}

func ensureSigningKey(ctx context.Context, st *store.Store, existing string) ([]byte, error) {
	if strings.TrimSpace(existing) != "" {
		decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(existing))
		if err == nil && len(decoded) >= 32 {
			return decoded, nil
		}
	}
	key, err := GenerateSigningKey()
	if err != nil {
		return nil, err
	}
	if err := st.SetSetting(ctx, SettingKeyCookieSecret, base64.RawStdEncoding.EncodeToString(key)); err != nil {
		return nil, fmt.Errorf("auth: persist cookie signing key: %w", err)
	}
	return key, nil
}

func isValidMode(mode string) bool {
	return mode == ModeOpen || mode == ModeStatic || mode == ModeDynamic
}

func truncateString(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
