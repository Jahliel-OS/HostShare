package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hostshare/internal/auth"
	"hostshare/internal/store"
)

type ctxKey string

const sessionContextKey ctxKey = "hostshare_session"

// AuthStatusDTO reports the Host's active auth mode and caller session status.
type AuthStatusDTO struct {
	Mode          string `json:"mode"`
	Domain        string `json:"domain"`
	Authenticated bool   `json:"authenticated"`
	Username      string `json:"username,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	ExpiresAt     string `json:"expires_at,omitempty"`
}

// LoginResponseDTO matches the locked Milestone 4 POST /api/v1/auth/login response contract.
type LoginResponseDTO struct {
	Username  string `json:"username"`
	Domain    string `json:"domain"`
	SessionID string `json:"session_id"`
	ExpiresAt string `json:"expires_at"`
}

type loginPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Code     string `json:"code"`
}

// SessionFromContext returns the authenticated session attached by requireSession.
func SessionFromContext(ctx context.Context) (store.SessionRecord, bool) {
	sess, ok := ctx.Value(sessionContextKey).(store.SessionRecord)
	return sess, ok
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			next(w, r)
			return
		}
		sess, err := s.auth.AuthenticateRequest(r.Context(), r, s.clientIP(r))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		ctx := context.WithValue(r.Context(), sessionContextKey, sess)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeJSON(w, http.StatusOK, AuthStatusDTO{
			Mode:          auth.ModeOpen,
			Domain:        s.Domain(),
			Authenticated: true,
		})
		return
	}

	dto := AuthStatusDTO{
		Mode:          s.auth.Mode(),
		Domain:        s.Domain(),
		Authenticated: false,
	}
	if sess, err := s.auth.AuthenticateRequest(r.Context(), r, s.clientIP(r)); err == nil {
		dto.Authenticated = true
		dto.Username = sess.Username
		dto.SessionID = sess.ID
		dto.ExpiresAt = sess.ExpiresAt.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_disabled", "authentication service is not configured")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	defer r.Body.Close()

	var payload loginPayload
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&payload); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds limit")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain a single JSON object")
		return
	}

	secret := payload.Password
	if secret == "" && payload.Code != "" {
		secret = payload.Code
	}

	res, err := s.auth.Login(
		r.Context(),
		payload.Username,
		secret,
		s.Domain(),
		s.clientIP(r),
		r.UserAgent(),
	)
	if err != nil {
		var rlErr *auth.RateLimitError
		if errors.As(err, &rlErr) {
			secs := int(math.Ceil(rlErr.RetryAfter.Seconds()))
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, http.StatusTooManyRequests, "rate_limited", rlErr.Error())
			return
		}
		if errors.Is(err, auth.ErrInvalidUsername) {
			writeError(w, http.StatusBadRequest, "invalid_username", "username must be 1 to 64 valid characters")
			return
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid credentials")
			return
		}
		writeError(w, http.StatusInternalServerError, "auth_error", "authentication failed")
		return
	}

	http.SetCookie(w, auth.BuildSessionCookie(res.CookieValue, res.Session.ExpiresAt, s.isSecureRequest(r)))
	writeJSON(w, http.StatusOK, LoginResponseDTO{
		Username:  res.Session.Username,
		Domain:    res.Domain,
		SessionID: res.Session.ID,
		ExpiresAt: res.Session.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		sessionID, err := s.auth.Logout(r.Context(), r, s.clientIP(r))
		if err == nil && sessionID != "" {
			s.hub.DisconnectSession(sessionID)
		}
	}
	http.SetCookie(w, auth.BuildClearCookie(s.isSecureRequest(r)))
	writeJSON(w, http.StatusOK, map[string]bool{"logged_out": true})
}

func (s *Server) clientIP(r *http.Request) string {
	if s.trustedProxies != nil {
		return s.trustedProxies.ClientIP(r)
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func (s *Server) isSecureRequest(r *http.Request) bool {
	if s.forceHTTPS {
		return true
	}
	if s.trustedProxies != nil {
		return s.trustedProxies.IsHTTPS(r)
	}
	return r.TLS != nil
}
