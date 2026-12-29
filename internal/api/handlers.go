package api

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"math"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
)

const (
	maxRequestBodyBytes = 4096
	maxRequestMsgRunes  = 280
	maxClientNameRunes  = 64
)

// FileItemDTO matches the locked Option A JSON contract for GET /api/v1/files,
// extended with normalized folder metadata (never exposing absolute OS paths).
type FileItemDTO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	SizeBytes    int64  `json:"size_bytes"`
	MimeType     string `json:"mime_type"`
	ModifiedAt   string `json:"modified_at"`
	ETag         string `json:"etag"`
	HasThumbnail bool   `json:"has_thumbnail"`
	MediaType    string `json:"media_type"`
	RootID       int64  `json:"root_id"`
	RootName     string `json:"root_name"`
	RelDir       string `json:"rel_dir"`
}

// FolderSummaryDTO describes a shared root or nested subfolder without exposing OS paths.
type FolderSummaryDTO struct {
	RootID     int64  `json:"root_id"`
	RootName   string `json:"root_name"`
	RelDir     string `json:"rel_dir"`
	Name       string `json:"name"`
	ItemCount  int    `json:"item_count"`
	TotalBytes int64  `json:"total_bytes"`
}

// HostInfoDTO describes basic Host identity and runtime state.
type HostInfoDTO struct {
	Domain          string `json:"domain"`
	Status          string `json:"status"`
	FileCount       int    `json:"file_count"`
	FFmpegAvailable bool   `json:"ffmpeg_available"`
}

type createRequestPayload struct {
	ClientName string `json:"client_name"`
	Message    string `json:"message"`
}

// FileRequestDTO represents a persisted 1-way client file request.
type FileRequestDTO struct {
	ID         string `json:"id"`
	ClientName string `json:"client_name"`
	Message    string `json:"message"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	records, err := s.store.ListFiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list files")
		return
	}

	items := make([]FileItemDTO, 0, len(records))
	for _, rec := range records {
		items = append(items, FileItemDTO{
			ID:           rec.ID,
			Name:         rec.Name,
			SizeBytes:    rec.SizeBytes,
			MimeType:     rec.MimeType,
			ModifiedAt:   rec.ModifiedAt.UTC().Format(time.RFC3339),
			ETag:         rec.ETag,
			HasThumbnail: rec.HasThumbnail,
			MediaType:    rec.MediaType,
			RootID:       rec.RootID,
			RootName:     rec.RootName,
			RelDir:       rec.RelDir,
		})
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	records, err := s.store.ListFiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to list folders")
		return
	}

	type folderKey struct {
		rootID int64
		relDir string
	}
	agg := make(map[folderKey]*FolderSummaryDTO)
	addCount := func(rootID int64, rootName, relDir, displayName string, size int64) {
		k := folderKey{rootID: rootID, relDir: relDir}
		entry, ok := agg[k]
		if !ok {
			entry = &FolderSummaryDTO{
				RootID:   rootID,
				RootName: rootName,
				RelDir:   relDir,
				Name:     displayName,
			}
			agg[k] = entry
		}
		entry.ItemCount++
		entry.TotalBytes += size
	}

	for _, rec := range records {
		addCount(rec.RootID, rec.RootName, "", rec.RootName, rec.SizeBytes)
		if rec.RelDir == "" {
			continue
		}
		parts := strings.Split(rec.RelDir, "/")
		curr := ""
		for _, seg := range parts {
			if seg == "" {
				continue
			}
			if curr == "" {
				curr = seg
			} else {
				curr = path.Join(curr, seg)
			}
			addCount(rec.RootID, rec.RootName, curr, seg, rec.SizeBytes)
		}
	}

	out := make([]FolderSummaryDTO, 0, len(agg))
	for _, entry := range agg {
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RootID != out[j].RootID {
			return out[i].RootID < out[j].RootID
		}
		return out[i].RelDir < out[j].RelDir
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleHostInfo(w http.ResponseWriter, r *http.Request) {
	records, err := s.store.ListFiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to inspect host catalog")
		return
	}
	writeJSON(w, http.StatusOK, HostInfoDTO{
		Domain:          s.Domain(),
		Status:          "online",
		FileCount:       len(records),
		FFmpegAvailable: s.thumbs != nil && s.thumbs.FFmpegAvailable(),
	})
}

func (s *Server) handleCreateRequest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	defer r.Body.Close()

	var payload createRequestPayload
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

	message, ok := sanitizeText(payload.Message)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_utf8", "message must be valid UTF-8")
		return
	}
	if message == "" {
		writeError(w, http.StatusBadRequest, "empty_message", "message must not be empty")
		return
	}
	if utf8.RuneCountInString(message) > maxRequestMsgRunes {
		writeError(w, http.StatusBadRequest, "message_too_long", "message must not exceed 280 characters")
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
		clientName = "anonymous"
	}
	if utf8.RuneCountInString(clientName) > maxClientNameRunes {
		writeError(w, http.StatusBadRequest, "client_name_too_long", "client_name must not exceed 64 characters")
		return
	}

	if s.auth != nil {
		if allowed, retryAfter := s.auth.AllowFileRequest(clientName); !allowed {
			secs := int(math.Ceil(retryAfter.Seconds()))
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, http.StatusTooManyRequests, "request_rate_limited", "too many file requests; please wait before submitting another")
			return
		}
	}

	escapedMessage := html.EscapeString(message)
	escapedClientName := html.EscapeString(clientName)

	reqID, err := catalog.NewUUID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "id_error", "failed to generate request id")
		return
	}

	created, err := s.store.CreateFileRequest(r.Context(), store.FileRequest{
		ID:         reqID,
		ClientName: escapedClientName,
		Message:    escapedMessage,
		Status:     "pending",
		CreatedAt:  time.Now().UTC(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to persist file request")
		return
	}

	writeJSON(w, http.StatusCreated, FileRequestDTO{
		ID:         created.ID,
		ClientName: created.ClientName,
		Message:    created.Message,
		Status:     created.Status,
		CreatedAt:  created.CreatedAt.UTC().Format(time.RFC3339),
	})
}

// sanitizeText removes control characters, collapses line breaks/tabs to spaces, and trims whitespace.
func sanitizeText(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := false
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == '\t' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if r == ' ' {
			if lastSpace {
				continue
			}
			lastSpace = true
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String()), true
}
