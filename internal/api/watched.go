package api

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"time"
	"unicode/utf8"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
)

// WatchedStateDTO represents a client's watched progress for one shared file.
type WatchedStateDTO struct {
	FileID          string  `json:"file_id"`
	Watched         bool    `json:"watched"`
	PositionSeconds float64 `json:"position_seconds"`
	UpdatedAt       string  `json:"updated_at"`
}

type updateWatchedPayload struct {
	ClientName      string  `json:"client_name"`
	Watched         bool    `json:"watched"`
	PositionSeconds float64 `json:"position_seconds"`
}

func (s *Server) handleListWatched(w http.ResponseWriter, r *http.Request) {
	rawName := r.URL.Query().Get("client_name")
	clientName, ok := sanitizeText(rawName)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_utf8", "client_name must be valid UTF-8")
		return
	}
	if sess, hasSession := SessionFromContext(r.Context()); hasSession && sess.Username != "" {
		clientName = sess.Username
	}
	if clientName == "" {
		writeJSON(w, http.StatusOK, []WatchedStateDTO{})
		return
	}
	if utf8.RuneCountInString(clientName) > maxClientNameRunes {
		writeError(w, http.StatusBadRequest, "client_name_too_long", "client_name must not exceed 64 characters")
		return
	}

	records, err := s.store.ListWatchedByClient(r.Context(), clientName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list watched state")
		return
	}

	out := make([]WatchedStateDTO, 0, len(records))
	for _, rec := range records {
		out = append(out, WatchedStateDTO{
			FileID:          rec.FileID,
			Watched:         rec.Watched,
			PositionSeconds: rec.PositionSeconds,
			UpdatedAt:       rec.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpsertWatched(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "file id must be a valid UUID")
		return
	}
	fileID := catalog.NormalizeUUID(rawID)

	if _, err := s.store.GetFileByID(r.Context(), fileID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to verify file")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	defer r.Body.Close()

	var payload updateWatchedPayload
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain a single JSON object")
		return
	}

	clientName, ok := sanitizeText(payload.ClientName)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_utf8", "client_name must be valid UTF-8")
		return
	}
	if sess, hasSession := SessionFromContext(r.Context()); hasSession && sess.Username != "" {
		clientName = sess.Username
	}
	if clientName == "" {
		writeError(w, http.StatusBadRequest, "empty_client_name", "client_name must not be empty")
		return
	}
	if utf8.RuneCountInString(clientName) > maxClientNameRunes {
		writeError(w, http.StatusBadRequest, "client_name_too_long", "client_name must not exceed 64 characters")
		return
	}
	if math.IsNaN(payload.PositionSeconds) || math.IsInf(payload.PositionSeconds, 0) || payload.PositionSeconds < 0 {
		writeError(w, http.StatusBadRequest, "invalid_position", "position_seconds must be a non-negative finite number")
		return
	}

	now := time.Now().UTC()
	err := s.store.UpsertWatchedState(r.Context(), store.WatchedState{
		ClientName:      clientName,
		FileID:          fileID,
		Watched:         payload.Watched,
		PositionSeconds: payload.PositionSeconds,
		UpdatedAt:       now,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to save watched state")
		return
	}

	writeJSON(w, http.StatusOK, WatchedStateDTO{
		FileID:          fileID,
		Watched:         payload.Watched,
		PositionSeconds: payload.PositionSeconds,
		UpdatedAt:       now.Format(time.RFC3339),
	})
}
