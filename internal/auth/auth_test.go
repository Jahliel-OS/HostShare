package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostshare/internal/store"
)

func TestArgon2idPasswordHashVerifyAndNoPlaintextPersistence(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "auth.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	const secret = "nerv-magi-secret-2026!"
	hash, err := HashPassword(secret)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	if strings.Contains(hash, secret) {
		t.Fatalf("hash leaked plaintext secret")
	}

	ok, err := VerifyPassword(secret, hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword valid = (%v, %v), want (true, nil)", ok, err)
	}
	wrong, err := VerifyPassword("wrong-password", hash)
	if err != nil || wrong {
		t.Fatalf("VerifyPassword wrong = (%v, %v), want (false, nil)", wrong, err)
	}

	svc, err := NewService(ctx, st, Config{
		InitialMode:           ModeStatic,
		InitialStaticPassword: secret,
		OverrideModeFromCLI:   true,
		OverrideStaticFromCLI: true,
	})
	if err != nil {
		t.Fatalf("NewService static: %v", err)
	}

	// Confirm settings table never stores the plaintext password.
	settings, err := st.ListSettings(ctx)
	if err != nil {
		t.Fatalf("ListSettings: %v", err)
	}
	for k, v := range settings {
		if strings.Contains(v, secret) {
			t.Fatalf("setting %q stored plaintext password!", k)
		}
	}
	if !strings.HasPrefix(settings[SettingKeyStaticHash], "$argon2id$") {
		t.Fatalf("expected Argon2id hash in settings, got %q", settings[SettingKeyStaticHash])
	}

	res, err := svc.Login(ctx, "alex", secret, "my-host", "192.168.1.50", "TestUA")
	if err != nil {
		t.Fatalf("Login valid static password: %v", err)
	}
	if res.Session.Username != "alex" || res.Domain != "my-host" || res.Session.ID == "" {
		t.Fatalf("unexpected login result: %+v", res)
	}
}

func TestLoginRateLimiterExponentialBackoffAndLockout(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "rl.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(ctx, st, Config{
		InitialMode:           ModeStatic,
		InitialStaticPassword: "correct-horse-battery",
		OverrideModeFromCLI:   true,
		OverrideStaticFromCLI: true,
		LoginRateLimit: LoginRateLimitConfig{
			MaxFreeAttempts: 3,
			BaseLockout:     15 * time.Second,
			MaxLockout:      60 * time.Second,
			ResetWindow:     10 * time.Minute,
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Attempts 1, 2, 3 fail with ErrInvalidCredentials; 3rd triggers 15s lockout.
	for i := 1; i <= 3; i++ {
		_, err := svc.Login(ctx, "alex", "bad", "my-host", "203.0.113.10", "UA")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: got %v, want ErrInvalidCredentials", i, err)
		}
	}

	// Immediately locked out for 15s even if correct password is tried!
	_, err = svc.Login(ctx, "alex", "correct-horse-battery", "my-host", "203.0.113.10", "UA")
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) || rlErr.RetryAfter != 15*time.Second {
		t.Fatalf("expected 15s RateLimitError, got %v", err)
	}

	// Different IP is unaffected.
	if _, err := svc.Login(ctx, "sam", "correct-horse-battery", "my-host", "203.0.113.20", "UA"); err != nil {
		t.Fatalf("different IP should not be locked out: %v", err)
	}

	// Advance past first 15s lockout; another failure doubles lockout to 30s!
	now = now.Add(16 * time.Second)
	_, err = svc.Login(ctx, "alex", "still-bad", "my-host", "203.0.113.10", "UA")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials after first window, got %v", err)
	}
	_, err = svc.Login(ctx, "alex", "correct-horse-battery", "my-host", "203.0.113.10", "UA")
	if !errors.As(err, &rlErr) || rlErr.RetryAfter != 30*time.Second {
		t.Fatalf("expected doubled 30s RateLimitError, got %v", err)
	}

	// Advance past 30s lockout -> valid login succeeds and resets counters.
	now = now.Add(31 * time.Second)
	if _, err := svc.Login(ctx, "alex", "correct-horse-battery", "my-host", "203.0.113.10", "UA"); err != nil {
		t.Fatalf("expected login success after lockout expiry: %v", err)
	}
}

func TestDynamicCodeRotationAutoExpiryAndSessionPreservation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "dyn.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(ctx, st, Config{
		InitialMode:           ModeDynamic,
		InitialDynamicTTL:     15 * time.Minute,
		OverrideModeFromCLI:   true,
		OverrideDynamicTTLCLI: true,
		Now:                   func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService dynamic: %v", err)
	}

	state1, err := svc.AdminState(ctx)
	if err != nil || state1.DynamicCode == "" {
		t.Fatalf("expected initial dynamic code, got (%+v, %v)", state1, err)
	}

	// Login works with normalized lowercase / hyphen-stripped code.
	normCode := strings.ToLower(strings.ReplaceAll(state1.DynamicCode, "-", ""))
	loginRes, err := svc.Login(ctx, "asuka", normCode, "tokyo-3", "10.0.0.5", "Browser")
	if err != nil {
		t.Fatalf("Login with dynamic code1 failed: %v", err)
	}

	// Rotate code explicitly.
	state2, err := svc.RotateDynamicCode(ctx, "127.0.0.1")
	if err != nil || state2.DynamicCode == "" || state2.DynamicCode == state1.DynamicCode {
		t.Fatalf("expected fresh rotated code, got %+v (prev=%q) err=%v", state2, state1.DynamicCode, err)
	}

	// Old code rejected for new logins; new code accepted.
	if _, err := svc.Login(ctx, "shinji", state1.DynamicCode, "tokyo-3", "10.0.0.6", "Browser"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old code should fail new login, got %v", err)
	}
	if _, err := svc.Login(ctx, "shinji", state2.DynamicCode, "tokyo-3", "10.0.0.6", "Browser"); err != nil {
		t.Fatalf("new rotated code should succeed: %v", err)
	}

	// Existing session from code #1 MUST remain completely valid!
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files", nil)
	req.AddCookie(BuildSessionCookie(loginRes.CookieValue, loginRes.Session.ExpiresAt, false))
	gotSess, err := svc.AuthenticateRequest(ctx, req, "10.0.0.5")
	if err != nil || gotSess.ID != loginRes.Session.ID {
		t.Fatalf("existing session invalidated by dynamic code rotation! got=(%+v, %v)", gotSess, err)
	}

	// Tampered cookie signature is rejected.
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/files", nil)
	badReq.AddCookie(&http.Cookie{Name: CookieName, Value: loginRes.CookieValue + "tamper"})
	if _, err := svc.AuthenticateRequest(ctx, badReq, "10.0.0.5"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for tampered cookie, got %v", err)
	}

	// Advancing clock past TTL auto-rotates dynamic code.
	now = now.Add(16 * time.Minute)
	state3, err := svc.AdminState(ctx)
	if err != nil || state3.DynamicCode == state2.DynamicCode {
		t.Fatalf("expected TTL expiry auto-rotation, got %+v err=%v", state3, err)
	}
}
