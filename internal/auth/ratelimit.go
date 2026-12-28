package auth

import (
	"sync"
	"time"
)

// LoginRateLimitConfig tunes per-IP exponential backoff and lockout behavior.
type LoginRateLimitConfig struct {
	MaxFreeAttempts int
	BaseLockout     time.Duration
	MaxLockout      time.Duration
	ResetWindow     time.Duration
}

// DefaultLoginRateLimitConfig returns conservative login brute-force protections.
func DefaultLoginRateLimitConfig() LoginRateLimitConfig {
	return LoginRateLimitConfig{
		MaxFreeAttempts: 5,
		BaseLockout:     15 * time.Second,
		MaxLockout:      15 * time.Minute,
		ResetWindow:     30 * time.Minute,
	}
}

type ipFailState struct {
	failures     int
	lockoutLevel int
	lockedUntil  time.Time
	lastAttempt  time.Time
}

// LoginRateLimiter tracks per-IP login failures with exponential backoff lockouts.
type LoginRateLimiter struct {
	cfg LoginRateLimitConfig

	mu     sync.Mutex
	states map[string]*ipFailState
}

// NewLoginRateLimiter constructs a per-IP login rate limiter.
func NewLoginRateLimiter(cfg LoginRateLimitConfig) *LoginRateLimiter {
	def := DefaultLoginRateLimitConfig()
	if cfg.MaxFreeAttempts <= 0 {
		cfg.MaxFreeAttempts = def.MaxFreeAttempts
	}
	if cfg.BaseLockout <= 0 {
		cfg.BaseLockout = def.BaseLockout
	}
	if cfg.MaxLockout <= 0 {
		cfg.MaxLockout = def.MaxLockout
	}
	if cfg.MaxLockout < cfg.BaseLockout {
		cfg.MaxLockout = cfg.BaseLockout
	}
	if cfg.ResetWindow <= 0 {
		cfg.ResetWindow = def.ResetWindow
	}
	return &LoginRateLimiter{
		cfg:    cfg,
		states: make(map[string]*ipFailState),
	}
}

// Check reports whether ip may attempt login at now, returning remaining lockout if blocked.
func (l *LoginRateLimiter) Check(ip string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	st, ok := l.states[ip]
	if !ok {
		return true, 0
	}
	if now.Sub(st.lastAttempt) >= l.cfg.ResetWindow && !now.Before(st.lockedUntil) {
		delete(l.states, ip)
		return true, 0
	}
	if now.Before(st.lockedUntil) {
		return false, st.lockedUntil.Sub(now)
	}
	return true, 0
}

// RecordFailure records an invalid credential attempt and activates exponential lockout when threshold is reached.
func (l *LoginRateLimiter) RecordFailure(ip string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.pruneStaleLocked(now)

	st, ok := l.states[ip]
	if !ok {
		st = &ipFailState{}
		l.states[ip] = st
	} else if now.Sub(st.lastAttempt) >= l.cfg.ResetWindow && !now.Before(st.lockedUntil) {
		st.failures = 0
		st.lockoutLevel = 0
		st.lockedUntil = time.Time{}
	}

	st.lastAttempt = now
	st.failures++

	if st.failures < l.cfg.MaxFreeAttempts {
		return false, 0
	}

	// Compute exponential backoff: BaseLockout * 2^(lockoutLevel), capped at MaxLockout.
	backoff := l.cfg.BaseLockout
	for i := 0; i < st.lockoutLevel; i++ {
		if backoff >= l.cfg.MaxLockout/2 {
			backoff = l.cfg.MaxLockout
			break
		}
		backoff *= 2
	}
	if backoff > l.cfg.MaxLockout {
		backoff = l.cfg.MaxLockout
	}

	st.lockoutLevel++
	st.lockedUntil = now.Add(backoff)
	return true, backoff
}

// RecordSuccess clears failure counters for ip after valid authentication.
func (l *LoginRateLimiter) RecordSuccess(ip string) {
	l.mu.Lock()
	delete(l.states, ip)
	l.mu.Unlock()
}

func (l *LoginRateLimiter) pruneStaleLocked(now time.Time) {
	if len(l.states) < 256 {
		return
	}
	for k, st := range l.states {
		if now.Sub(st.lastAttempt) >= l.cfg.ResetWindow && !now.Before(st.lockedUntil) {
			delete(l.states, k)
		}
	}
}

// RequestRateLimiter enforces a per-user sliding window cap on 1-way file requests.
type RequestRateLimiter struct {
	maxRequests int
	window      time.Duration

	mu      sync.Mutex
	history map[string][]time.Time
}

// NewRequestRateLimiter constructs a per-username request limiter (default 5 req / 60s).
func NewRequestRateLimiter(maxRequests int, window time.Duration) *RequestRateLimiter {
	if maxRequests <= 0 {
		maxRequests = 5
	}
	if window <= 0 {
		window = 60 * time.Second
	}
	return &RequestRateLimiter{
		maxRequests: maxRequests,
		window:      window,
		history:     make(map[string][]time.Time),
	}
}

// Allow checks and records a 1-way file request for username at now.
func (r *RequestRateLimiter) Allow(username string, now time.Time) (bool, time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	cutoff := now.Add(-r.window)
	prev := r.history[username]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= r.maxRequests {
		r.history[username] = kept
		retryAfter := kept[0].Add(r.window).Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter
	}

	kept = append(kept, now)
	r.history[username] = kept
	return true, 0
}
