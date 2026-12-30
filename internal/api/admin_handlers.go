package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
)

const (
	SettingKeyDomain            = "domain"
	SettingKeyBandwidthLimitBPS = "bandwidth_limit_bps"
	SettingKeyMaxStreams        = "max_concurrent_streams"
	maxDomainRunes              = 64
	maxAdminBodyBytes           = 16384
)

// TelemetryDTO matches the locked Milestone 3 Host Admin telemetry contract (with additive M4 fields).
type TelemetryDTO struct {
	HostOnline           bool   `json:"host_online"`
	Domain               string `json:"domain"`
	PublicURL            string `json:"public_url"`
	ActiveClients        int    `json:"active_clients"`
	CurrentUploadBPS     int64  `json:"current_upload_bps"`
	BandwidthLimitBPS    int64  `json:"bandwidth_limit_bps"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams"`
	ActiveStreams        int    `json:"active_streams"`
	IndexedFiles         int    `json:"indexed_files"`
	PendingRequests      int    `json:"pending_requests"`
	AutostartEnabled     bool   `json:"autostart_enabled"`
	AuthMode             string `json:"auth_mode"`
	TransportMode        string `json:"transport_mode"`
	ActiveSessions       int    `json:"active_sessions"`
	DataDir              string `json:"data_dir,omitempty"`
	TranscodeHWAccel     string `json:"transcode_hwaccel"`
	ActiveTranscodes     int    `json:"active_transcodes"`
	ActiveGPUTranscodes  int    `json:"active_gpu_transcodes"`
}

// SharedFolderDTO describes a configured shared root folder.
type SharedFolderDTO struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	Label     string `json:"label"`
	FileCount int    `json:"file_count"`
	CreatedAt string `json:"created_at"`
}

// SettingsDTO describes Host runtime & startup settings.
type SettingsDTO struct {
	Domain               string `json:"domain"`
	BandwidthLimitBPS    int64  `json:"bandwidth_limit_bps"`
	MaxConcurrentStreams int    `json:"max_concurrent_streams"`
	AutostartEnabled     bool   `json:"autostart_enabled"`
	TranscodeHWAccel     string `json:"transcode_hwaccel"`
}

type addFolderPayload struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

type deleteFolderPayload struct {
	ID int64 `json:"id"`
}

type patchRequestPayload struct {
	Status string `json:"status"`
}

type updateSettingsPayload struct {
	Domain               *string `json:"domain"`
	BandwidthLimitBPS    *int64  `json:"bandwidth_limit_bps"`
	MaxConcurrentStreams *int    `json:"max_concurrent_streams"`
	AutostartEnabled     *bool   `json:"autostart_enabled"`
	TranscodeHWAccel     *string `json:"transcode_hwaccel"`
}

type powerPayload struct {
	Online *bool `json:"online"`
}

func (a *AdminServer) handleTelemetry(w http.ResponseWriter, r *http.Request) {
	fileCount, err := a.store.CountFiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to count indexed files")
		return
	}
	pendingCount, err := a.store.CountPendingRequests(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to count pending requests")
		return
	}
	autostartEnabled, err := a.autostart.IsEnabled()
	if err != nil {
		autostartEnabled = false
	}

	limiter := a.host.Limiter()
	authMode := "open"
	activeSessions := 0
	if a.auth != nil {
		authMode = a.auth.Mode()
		if list, listErr := a.auth.ListActiveSessions(r.Context()); listErr == nil {
			activeSessions = len(list)
		}
	}
	trStatus := a.host.TransportStatus()
	tcStatus := a.currentTranscodeStatus(r.Context())
	activeTranscodes := 0
	activeGPUTranscodes := 0
	for _, sess := range tcStatus.ActiveSessions {
		if sess.Tier == "transcode" {
			activeTranscodes++
			if sess.UsingGPU {
				activeGPUTranscodes++
			}
		}
	}
	writeJSON(w, http.StatusOK, TelemetryDTO{
		HostOnline:           a.host.IsOnline(),
		Domain:               a.host.Domain(),
		PublicURL:            trStatus.PublicURL,
		ActiveClients:        a.host.ActiveClients(),
		CurrentUploadBPS:     limiter.CurrentUploadBPS(),
		BandwidthLimitBPS:    limiter.LimitBPS(),
		MaxConcurrentStreams: limiter.MaxStreams(),
		ActiveStreams:        limiter.ActiveStreams(),
		IndexedFiles:         fileCount,
		PendingRequests:      pendingCount,
		AutostartEnabled:     autostartEnabled,
		AuthMode:             authMode,
		TransportMode:        trStatus.Mode,
		ActiveSessions:       activeSessions,
		DataDir:              a.host.DataDir(),
		TranscodeHWAccel:     string(tcStatus.Mode),
		ActiveTranscodes:     activeTranscodes,
		ActiveGPUTranscodes:  activeGPUTranscodes,
	})
}

func (a *AdminServer) handleListFolders(w http.ResponseWriter, r *http.Request) {
	roots, err := a.store.ListSharedRoots(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list shared folders")
		return
	}
	counts, err := a.store.CountFilesByRoot(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to count files by folder")
		return
	}

	out := make([]SharedFolderDTO, 0, len(roots))
	for _, root := range roots {
		out = append(out, SharedFolderDTO{
			ID:        root.ID,
			Path:      root.Path,
			Label:     root.Label,
			FileCount: counts[root.ID],
			CreatedAt: root.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *AdminServer) handleAddFolder(w http.ResponseWriter, r *http.Request) {
	var payload addFolderPayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}
	rawPath := strings.TrimSpace(payload.Path)
	if rawPath == "" {
		writeError(w, http.StatusBadRequest, "invalid_path", "folder path must not be empty")
		return
	}

	canonical, err := catalog.CanonicalRoot(rawPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_folder", "folder does not exist or is not a readable directory")
		return
	}

	label, ok := sanitizeText(payload.Label)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_utf8", "label must be valid UTF-8")
		return
	}
	if label == "" {
		label = filepath.Base(canonical)
	}

	root, err := a.store.EnsureSharedRoot(r.Context(), canonical, label)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to save shared folder")
		return
	}

	stats, err := a.indexer.ScanRoot(r.Context(), root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "index_error", "failed to index shared folder")
		return
	}

	if a.watcher != nil {
		_ = a.watcher.SyncRoots(r.Context())
	}
	a.host.BroadcastCatalogUpdated()

	writeJSON(w, http.StatusCreated, SharedFolderDTO{
		ID:        root.ID,
		Path:      root.Path,
		Label:     root.Label,
		FileCount: stats.Indexed,
		CreatedAt: root.CreatedAt.UTC().Format(time.RFC3339),
	})
}

func (a *AdminServer) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.PathValue("id"))
	if rawID == "" {
		rawID = strings.TrimSpace(r.URL.Query().Get("id"))
	}

	var id int64
	if rawID != "" {
		parsed, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_id", "folder id must be a positive integer")
			return
		}
		id = parsed
	} else {
		var payload deleteFolderPayload
		if !decodeAdminJSON(w, r, &payload) {
			return
		}
		if payload.ID <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_id", "folder id must be a positive integer")
			return
		}
		id = payload.ID
	}

	err := a.store.DeleteSharedRoot(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "shared folder not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to remove shared folder")
		return
	}

	if a.watcher != nil {
		_ = a.watcher.SyncRoots(r.Context())
	}
	a.host.BroadcastCatalogUpdated()

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (a *AdminServer) handleRescanFolders(w http.ResponseWriter, r *http.Request) {
	stats, err := a.indexer.ScanAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "index_error", "failed to rescan shared folders")
		return
	}
	if a.watcher != nil {
		_ = a.watcher.SyncRoots(r.Context())
	}
	a.host.BroadcastCatalogUpdated()

	writeJSON(w, http.StatusOK, map[string]int{
		"indexed": stats.Indexed,
		"pruned":  stats.Pruned,
		"skipped": stats.Skipped,
	})
}

func (a *AdminServer) handleListRequests(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListFileRequests(r.Context(), 200)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list file requests")
		return
	}
	out := make([]FileRequestDTO, 0, len(items))
	for _, item := range items {
		out = append(out, FileRequestDTO{
			ID:         item.ID,
			ClientName: item.ClientName,
			Message:    item.Message,
			Status:     item.Status,
			CreatedAt:  item.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *AdminServer) handleGetRequest(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "request id must be a valid UUID")
		return
	}
	item, err := a.store.GetFileRequestByID(r.Context(), catalog.NormalizeUUID(rawID))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file request not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to load file request")
		return
	}
	writeJSON(w, http.StatusOK, FileRequestDTO{
		ID:         item.ID,
		ClientName: item.ClientName,
		Message:    item.Message,
		Status:     item.Status,
		CreatedAt:  item.CreatedAt.UTC().Format(time.RFC3339),
	})
}

func (a *AdminServer) handlePatchRequest(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "request id must be a valid UUID")
		return
	}

	var payload patchRequestPayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}
	status := strings.ToLower(strings.TrimSpace(payload.Status))
	if status != "fulfilled" && status != "dismissed" {
		writeError(w, http.StatusBadRequest, "invalid_status", `status must be "fulfilled" or "dismissed"`)
		return
	}

	updated, err := a.store.UpdateFileRequestStatus(r.Context(), catalog.NormalizeUUID(rawID), status)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file request not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to update file request")
		return
	}
	writeJSON(w, http.StatusOK, FileRequestDTO{
		ID:         updated.ID,
		ClientName: updated.ClientName,
		Message:    updated.Message,
		Status:     updated.Status,
		CreatedAt:  updated.CreatedAt.UTC().Format(time.RFC3339),
	})
}

func (a *AdminServer) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	autostartEnabled, err := a.autostart.IsEnabled()
	if err != nil {
		autostartEnabled = false
	}
	limiter := a.host.Limiter()
	tcStatus := a.currentTranscodeStatus(r.Context())
	writeJSON(w, http.StatusOK, SettingsDTO{
		Domain:               a.host.Domain(),
		BandwidthLimitBPS:    limiter.LimitBPS(),
		MaxConcurrentStreams: limiter.MaxStreams(),
		AutostartEnabled:     autostartEnabled,
		TranscodeHWAccel:     string(tcStatus.Mode),
	})
}

func (a *AdminServer) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var payload updateSettingsPayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}

	if payload.Domain != nil {
		cleaned, ok := sanitizeText(*payload.Domain)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_utf8", "domain must be valid UTF-8")
			return
		}
		if cleaned == "" {
			writeError(w, http.StatusBadRequest, "invalid_domain", "domain must not be empty")
			return
		}
		if utf8.RuneCountInString(cleaned) > maxDomainRunes {
			writeError(w, http.StatusBadRequest, "domain_too_long", "domain must not exceed 64 characters")
			return
		}
		if err := a.store.SetSetting(r.Context(), SettingKeyDomain, cleaned); err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", "failed to persist domain setting")
			return
		}
		a.host.SetDomain(cleaned)
	}

	if payload.BandwidthLimitBPS != nil {
		bps := *payload.BandwidthLimitBPS
		if bps < 0 {
			writeError(w, http.StatusBadRequest, "invalid_bandwidth", "bandwidth_limit_bps must be >= 0")
			return
		}
		if err := a.store.SetSetting(r.Context(), SettingKeyBandwidthLimitBPS, strconv.FormatInt(bps, 10)); err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", "failed to persist bandwidth setting")
			return
		}
		a.host.Limiter().SetLimitBPS(bps)
	}

	if payload.MaxConcurrentStreams != nil {
		maxStreams := *payload.MaxConcurrentStreams
		if maxStreams < 0 {
			writeError(w, http.StatusBadRequest, "invalid_max_streams", "max_concurrent_streams must be >= 0")
			return
		}
		if err := a.store.SetSetting(r.Context(), SettingKeyMaxStreams, strconv.Itoa(maxStreams)); err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", "failed to persist max concurrent streams")
			return
		}
		a.host.Limiter().SetMaxStreams(maxStreams)
	}

	if payload.AutostartEnabled != nil {
		if err := a.autostart.SetEnabled(*payload.AutostartEnabled); err != nil {
			writeError(w, http.StatusInternalServerError, "autostart_error", "failed to update OS startup registration")
			return
		}
	}

	if payload.TranscodeHWAccel != nil {
		_, valid, err := a.applyTranscodeMode(r.Context(), *payload.TranscodeHWAccel)
		if !valid {
			writeError(
				w,
				http.StatusBadRequest,
				"invalid_hwaccel_mode",
				"transcode_hwaccel must be auto, cpu, nvenc, qsv, videotoolbox, or vaapi",
			)
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", "failed to persist transcode_hwaccel setting")
			return
		}
	}

	if a.onSettingsChange != nil {
		a.onSettingsChange()
	}

	a.handleGetSettings(w, r)
}

func (a *AdminServer) handlePower(w http.ResponseWriter, r *http.Request) {
	var payload powerPayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}
	if payload.Online == nil {
		writeError(w, http.StatusBadRequest, "invalid_power", `missing required boolean field "online"`)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if *payload.Online {
		if err := a.host.ComeOnline(ctx); err != nil {
			writeError(w, http.StatusInternalServerError, "power_error", "failed to bring host online")
			return
		}
	} else {
		if err := a.host.GoOffline(ctx); err != nil {
			writeError(w, http.StatusInternalServerError, "power_error", "failed to take host offline")
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"host_online": a.host.IsOnline(),
		"public_url":  a.host.PublicURL(),
	})
}

func decodeAdminJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	defer r.Body.Close()

	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds limit")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain a single JSON object")
		return false
	}
	return true
}
