package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hostshare/internal/auth"
	"hostshare/internal/catalog"
	"hostshare/internal/store"
	"hostshare/internal/transport"
)

const (
	SettingKeyTransportMode           = "transport_mode"
	SettingKeyTransportPublicURL      = "transport_public_url"
	SettingKeyTransportTrustedProxies = "transport_trusted_proxies"
	SettingKeyTransportTSNetHostname  = "transport_tsnet_hostname"
	SettingKeyTransportTSNetFunnel    = "transport_tsnet_funnel"
)

// AdminAuthDTO describes Host authentication settings for the localhost Admin Console.
type AdminAuthDTO struct {
	Mode              string `json:"mode"`
	HasStaticPassword bool   `json:"has_static_password"`
	DynamicCode       string `json:"dynamic_code,omitempty"`
	DynamicExpiresAt  string `json:"dynamic_expires_at,omitempty"`
	DynamicTTLSeconds int    `json:"dynamic_ttl_seconds"`
}

// AdminSessionDTO describes an active client session visible to the Host Admin Console.
type AdminSessionDTO struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	ClientIP   string `json:"client_ip"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	LastSeenAt string `json:"last_seen_at"`
}

// AuditLogDTO describes a persisted security/download audit entry.
type AuditLogDTO struct {
	ID        int64  `json:"id"`
	EventType string `json:"event_type"`
	Username  string `json:"username"`
	ClientIP  string `json:"client_ip"`
	SessionID string `json:"session_id"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"created_at"`
}

type updateAuthPayload struct {
	Mode              *string `json:"mode"`
	StaticPassword    *string `json:"static_password"`
	DynamicTTLSeconds *int    `json:"dynamic_ttl_seconds"`
}

type updateTransportPayload struct {
	Mode           *string   `json:"mode"`
	PublicURL      *string   `json:"public_url"`
	TrustedProxies *[]string `json:"trusted_proxies"`
	TSNetHostname  *string   `json:"tsnet_hostname"`
	TSNetFunnel    *bool     `json:"tsnet_funnel"`
}

func toAdminAuthDTO(st auth.AdminAuthState) AdminAuthDTO {
	dto := AdminAuthDTO{
		Mode:              st.Mode,
		HasStaticPassword: st.HasStaticPassword,
		DynamicCode:       st.DynamicCode,
		DynamicTTLSeconds: st.DynamicTTLSeconds,
	}
	if !st.DynamicExpiresAt.IsZero() {
		dto.DynamicExpiresAt = st.DynamicExpiresAt.UTC().Format(time.RFC3339)
	}
	return dto
}

func (a *AdminServer) handleGetAuth(w http.ResponseWriter, r *http.Request) {
	if a.auth == nil {
		writeJSON(w, http.StatusOK, AdminAuthDTO{
			Mode:              auth.ModeOpen,
			DynamicTTLSeconds: int(auth.DefaultDynamicTTL.Seconds()),
		})
		return
	}
	st, err := a.auth.AdminState(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "auth_error", "failed to inspect auth state")
		return
	}
	writeJSON(w, http.StatusOK, toAdminAuthDTO(st))
}

func (a *AdminServer) handleUpdateAuth(w http.ResponseWriter, r *http.Request) {
	if a.auth == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_disabled", "authentication service is not configured")
		return
	}
	var payload updateAuthPayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}

	st, err := a.auth.Configure(r.Context(), auth.UpdateConfigInput{
		Mode:              payload.Mode,
		StaticPassword:    payload.StaticPassword,
		DynamicTTLSeconds: payload.DynamicTTLSeconds,
	}, "127.0.0.1")
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidMode):
			writeError(w, http.StatusBadRequest, "invalid_mode", `mode must be "open", "static", or "dynamic"`)
		case errors.Is(err, auth.ErrPasswordRequired):
			writeError(w, http.StatusBadRequest, "password_required", "a non-empty static password is required for static mode")
		case errors.Is(err, auth.ErrInvalidDynamicTTL):
			writeError(w, http.StatusBadRequest, "invalid_ttl", "dynamic_ttl_seconds must be between 60 and 604800")
		default:
			writeError(w, http.StatusInternalServerError, "auth_error", "failed to update auth configuration")
		}
		return
	}
	writeJSON(w, http.StatusOK, toAdminAuthDTO(st))
}

func (a *AdminServer) handleRotateDynamicCode(w http.ResponseWriter, r *http.Request) {
	if a.auth == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_disabled", "authentication service is not configured")
		return
	}
	st, err := a.auth.RotateDynamicCode(r.Context(), "127.0.0.1")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "auth_error", "failed to rotate dynamic access code")
		return
	}
	writeJSON(w, http.StatusOK, toAdminAuthDTO(st))
}

func (a *AdminServer) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if a.auth == nil {
		writeJSON(w, http.StatusOK, []AdminSessionDTO{})
		return
	}
	sessions, err := a.auth.ListActiveSessions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list active sessions")
		return
	}
	out := make([]AdminSessionDTO, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, AdminSessionDTO{
			ID:         s.ID,
			Username:   s.Username,
			ClientIP:   s.ClientIP,
			UserAgent:  s.UserAgent,
			CreatedAt:  s.CreatedAt.UTC().Format(time.RFC3339),
			ExpiresAt:  s.ExpiresAt.UTC().Format(time.RFC3339),
			LastSeenAt: s.LastSeenAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *AdminServer) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	if a.auth == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_disabled", "authentication service is not configured")
		return
	}
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "session id must be a valid UUID")
		return
	}
	id := catalog.NormalizeUUID(rawID)

	revoked, err := a.auth.RevokeSession(r.Context(), id, "127.0.0.1")
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to revoke session")
		return
	}

	// Instantly terminate any open WebSocket connections belonging to this session.
	a.host.DisconnectSession(id)

	writeJSON(w, http.StatusOK, map[string]any{
		"revoked":    true,
		"session_id": revoked.ID,
		"username":   revoked.Username,
	})
}

func (a *AdminServer) handleListAudit(w http.ResponseWriter, r *http.Request) {
	if a.auth == nil {
		writeJSON(w, http.StatusOK, []AuditLogDTO{})
		return
	}
	limit := 100
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 && parsed <= 500 {
			limit = parsed
		}
	}
	entries, err := a.auth.ListAuditLogs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list audit logs")
		return
	}
	out := make([]AuditLogDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, AuditLogDTO{
			ID:        e.ID,
			EventType: e.EventType,
			Username:  e.Username,
			ClientIP:  e.ClientIP,
			SessionID: e.SessionID,
			Detail:    e.Detail,
			CreatedAt: e.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *AdminServer) handleGetTransport(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.host.TransportStatus())
}

func (a *AdminServer) handleUpdateTransport(w http.ResponseWriter, r *http.Request) {
	var payload updateTransportPayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}

	nextCfg := a.host.TransportConfig()
	if payload.Mode != nil {
		nextCfg.Mode = strings.ToLower(strings.TrimSpace(*payload.Mode))
	}
	if payload.PublicURL != nil {
		nextCfg.PublicURL = strings.TrimSpace(*payload.PublicURL)
	}
	if payload.TrustedProxies != nil {
		cleaned := make([]string, 0, len(*payload.TrustedProxies))
		for _, entry := range *payload.TrustedProxies {
			if trimmed := strings.TrimSpace(entry); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		nextCfg.TrustedProxies = cleaned
	}
	if payload.TSNetHostname != nil {
		nextCfg.TSNetHostname = transport.SanitizeTSNetHostname(*payload.TSNetHostname)
	}
	if payload.TSNetFunnel != nil {
		nextCfg.TSNetFunnel = *payload.TSNetFunnel
	}

	if err := transport.ValidateConfig(nextCfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_transport", err.Error())
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	status, err := a.host.UpdateTransport(opCtx, nextCfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, "transport_error", err.Error())
		return
	}

	_ = a.store.SetSetting(r.Context(), SettingKeyTransportMode, nextCfg.Mode)
	_ = a.store.SetSetting(r.Context(), SettingKeyTransportPublicURL, nextCfg.PublicURL)
	_ = a.store.SetSetting(r.Context(), SettingKeyTransportTrustedProxies, strings.Join(nextCfg.TrustedProxies, ","))
	_ = a.store.SetSetting(r.Context(), SettingKeyTransportTSNetHostname, nextCfg.TSNetHostname)
	_ = a.store.SetSetting(r.Context(), SettingKeyTransportTSNetFunnel, strconv.FormatBool(nextCfg.TSNetFunnel))

	if a.auth != nil {
		a.auth.RecordAudit(
			r.Context(),
			"transport_updated",
			"host",
			"127.0.0.1",
			"",
			"Transport mode="+nextCfg.Mode+" funnel="+strconv.FormatBool(nextCfg.TSNetFunnel)+" url="+status.PublicURL,
		)
	}
	if a.onSettingsChange != nil {
		a.onSettingsChange()
	}

	writeJSON(w, http.StatusOK, status)
}
