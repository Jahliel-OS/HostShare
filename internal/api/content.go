package api

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
)

func (s *Server) handleFileContent(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "file id must be a valid UUID")
		return
	}

	rec, err := s.store.GetFileByID(r.Context(), catalog.NormalizeUUID(rawID))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to load file metadata")
		return
	}

	safePath, stat, err := catalog.ResolveSafePath(rec.RootPath, rec.RelPath)
	if err != nil {
		if errors.Is(err, catalog.ErrPathEscape) || errors.Is(err, catalog.ErrNotRegularFile) || errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
			return
		}
		writeError(w, http.StatusInternalServerError, "resolve_error", "failed to access file")
		return
	}

	f, err := os.Open(safePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
			return
		}
		writeError(w, http.StatusInternalServerError, "open_error", "failed to open file")
		return
	}
	defer f.Close()

	etag, err := catalog.ComputeETag(rec.ID, f, stat)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "etag_error", "failed to compute file fingerprint")
		return
	}

	intent, transferID := parseContentIntent(r)
	forceDownload := intent == intentDownload
	disposition := catalog.SafeContentDisposition(rec.Name, rec.MimeType, forceDownload)
	if !forceDownload && intent == intentPreview && strings.EqualFold(strings.TrimSpace(rec.MimeType), "application/pdf") {
		disposition = strings.Replace(disposition, "attachment;", "inline;", 1)
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", rec.MimeType)
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "no-cache")

	outW := w
	if s.limiter != nil && r.Method != http.MethodHead {
		if !s.limiter.TryAcquireStream() {
			w.Header().Set("Retry-After", "2")
			writeError(w, http.StatusServiceUnavailable, "too_many_streams", "maximum concurrent streams reached; please retry shortly")
			return
		}
		defer s.limiter.ReleaseStream()
		outW = s.limiter.WrapResponseWriter(w, r.Context())
	}

	if s.auth != nil && r.Method == http.MethodGet && !isBrowserProbeRange(r.Header.Get("Range"), stat.Size()) {
		username := ""
		sessionID := ""
		if sess, ok := SessionFromContext(r.Context()); ok {
			username = sess.Username
			sessionID = sess.ID
		}
		clientIP := s.clientIP(r)
		sessionKey := sessionID
		if sessionKey == "" {
			sessionKey = "ip:" + clientIP
		}
		eventType := classifyTransferEvent(intent, rec.MimeType)

		auditW := &auditStatusWriter{
			ResponseWriter: outW,
			onStatus: func(code int) {
				if code != http.StatusOK && code != http.StatusPartialContent {
					return
				}
				if s.auditDeduper.ShouldRecord(sessionKey, rec.ID, eventType, transferID) {
					s.auth.RecordAudit(r.Context(), eventType, username, clientIP, sessionID, rec.Name)
				}
			},
		}
		http.ServeContent(auditW, r, rec.Name, stat.ModTime(), f)
		auditW.finalize()
		return
	}

	http.ServeContent(outW, r, rec.Name, stat.ModTime(), f)
}

func (s *Server) handleFileThumb(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "file id must be a valid UUID")
		return
	}

	rec, err := s.store.GetFileByID(r.Context(), catalog.NormalizeUUID(rawID))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to load file metadata")
		return
	}

	safePath, stat, err := catalog.ResolveSafePath(rec.RootPath, rec.RelPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
		return
	}

	f, err := os.Open(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
		return
	}
	etag, etagErr := catalog.ComputeETag(rec.ID, f, stat)
	_ = f.Close()
	if etagErr != nil {
		writeError(w, http.StatusInternalServerError, "etag_error", "failed to compute file fingerprint")
		return
	}

	thumbPath, err := s.thumbs.GetOrCreate(r.Context(), rec, safePath, etag)
	if err != nil {
		if errors.Is(err, thumbs.ErrUnavailable) {
			writeError(w, http.StatusNotFound, "thumbnail_unavailable", "thumbnail not available for this file")
			return
		}
		writeError(w, http.StatusInternalServerError, "thumbnail_error", "failed to generate thumbnail")
		return
	}

	tf, err := os.Open(thumbPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "thumbnail_error", "failed to read thumbnail")
		return
	}
	defer tf.Close()

	tStat, err := tf.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "thumbnail_error", "failed to stat thumbnail")
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=86400")

	http.ServeContent(w, r, rec.ID+".jpg", tStat.ModTime(), tf)
}
