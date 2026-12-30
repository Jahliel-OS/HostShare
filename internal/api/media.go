package api

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"hostshare/internal/catalog"
	"hostshare/internal/media"
	"hostshare/internal/store"
)

type resolvedMediaFile struct {
	rec      store.FileRecord
	safePath string
	etag     string
}

func (s *Server) resolveMediaFile(w http.ResponseWriter, r *http.Request) (resolvedMediaFile, bool) {
	rawID := r.PathValue("id")
	if !catalog.IsValidUUID(rawID) {
		writeError(w, http.StatusBadRequest, "invalid_id", "file id must be a valid UUID")
		return resolvedMediaFile{}, false
	}

	rec, err := s.store.GetFileByID(r.Context(), catalog.NormalizeUUID(rawID))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return resolvedMediaFile{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to load file metadata")
		return resolvedMediaFile{}, false
	}

	safePath, stat, err := catalog.ResolveSafePath(rec.RootPath, rec.RelPath)
	if err != nil {
		if errors.Is(err, catalog.ErrPathEscape) || errors.Is(err, catalog.ErrNotRegularFile) || errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
			return resolvedMediaFile{}, false
		}
		writeError(w, http.StatusInternalServerError, "resolve_error", "failed to access file")
		return resolvedMediaFile{}, false
	}

	f, err := os.Open(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
		return resolvedMediaFile{}, false
	}
	etag, etagErr := catalog.ComputeETag(rec.ID, f, stat)
	_ = f.Close()
	if etagErr != nil {
		writeError(w, http.StatusInternalServerError, "etag_error", "failed to compute file fingerprint")
		return resolvedMediaFile{}, false
	}

	return resolvedMediaFile{
		rec:      rec,
		safePath: safePath,
		etag:     etag,
	}, true
}

func (s *Server) recordHLSStreamAudit(r *http.Request, rec store.FileRecord) {
	if s.auth == nil || r.Method != http.MethodGet {
		return
	}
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
	if s.auditDeduper.ShouldRecord(sessionKey, rec.ID, "stream", "") {
		s.auth.RecordAudit(r.Context(), "stream", username, clientIP, sessionID, rec.Name)
	}
}

func (s *Server) handleFileMediaInfo(w http.ResponseWriter, r *http.Request) {
	rf, ok := s.resolveMediaFile(w, r)
	if !ok {
		return
	}

	if s.media == nil {
		mode := media.ClassifyPlaybackMode(rf.rec.Name, rf.rec.MimeType, nil, false)
		writeJSON(w, http.StatusOK, media.MediaInfo{
			Mode:            mode,
			Qualities:       media.AvailableQualities(mode, false),
			Subtitles:       []media.SubtitleTrack{},
			FFmpegAvailable: false,
		})
		return
	}

	info, err := s.media.GetMediaInfo(r.Context(), rf.rec, rf.safePath, rf.etag)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "media_info_error", "failed to inspect media file")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleFileHLS(w http.ResponseWriter, r *http.Request) {
	if s.media == nil || !s.media.FFmpegAvailable() {
		writeError(w, http.StatusNotFound, "hls_unavailable", "media transcoding is unavailable on this host")
		return
	}

	quality, ok := media.ParseQualityPreset(r.PathValue("quality"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_quality", "quality must be original, 720p, or 480p")
		return
	}
	asset := strings.TrimSpace(r.PathValue("asset"))
	if asset == "" {
		writeError(w, http.StatusBadRequest, "invalid_asset", "missing hls asset name")
		return
	}

	rf, resolved := s.resolveMediaFile(w, r)
	if !resolved {
		return
	}

	assetPath, err := s.media.ResolveHLSFile(r.Context(), rf.rec, rf.safePath, rf.etag, quality, asset)
	if err != nil {
		switch {
		case errors.Is(err, media.ErrBusy):
			w.Header().Set("Retry-After", "2")
			writeError(w, http.StatusServiceUnavailable, "transcode_busy", "maximum concurrent transcodes reached; retry shortly")
		case errors.Is(err, media.ErrUnavailable):
			writeError(w, http.StatusNotFound, "hls_unavailable", "media transcoding is unavailable")
		case errors.Is(err, os.ErrNotExist):
			writeError(w, http.StatusNotFound, "not_found", "hls segment not found")
		default:
			writeError(w, http.StatusInternalServerError, "hls_error", "failed to prepare media stream")
		}
		return
	}

	f, err := os.Open(assetPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "hls segment not found")
		return
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hls_error", "failed to stat hls asset")
		return
	}

	contentType := "video/mp2t"
	if strings.HasSuffix(asset, ".m3u8") {
		contentType = "application/vnd.apple.mpegurl"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")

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

	s.recordHLSStreamAudit(r, rf.rec)
	http.ServeContent(outW, r, asset, stat.ModTime(), f)
}

func (s *Server) handleFileSubtitle(w http.ResponseWriter, r *http.Request) {
	if s.media == nil || !s.media.FFmpegAvailable() {
		writeError(w, http.StatusNotFound, "subtitles_unavailable", "subtitle extraction is unavailable")
		return
	}

	rawTrack := strings.TrimSpace(r.PathValue("track"))
	if !strings.HasSuffix(rawTrack, ".vtt") {
		writeError(w, http.StatusBadRequest, "invalid_subtitle", "subtitle path must end with .vtt")
		return
	}
	trackNum, err := strconv.Atoi(strings.TrimSuffix(rawTrack, ".vtt"))
	if err != nil || trackNum < 0 {
		writeError(w, http.StatusBadRequest, "invalid_subtitle", "invalid subtitle track index")
		return
	}

	rf, ok := s.resolveMediaFile(w, r)
	if !ok {
		return
	}

	vttPath, err := s.media.GetSubtitleVTT(r.Context(), rf.rec, rf.safePath, rf.etag, trackNum)
	if err != nil {
		switch {
		case errors.Is(err, media.ErrSubtitleNotFound), errors.Is(err, media.ErrUnavailable):
			writeError(w, http.StatusNotFound, "not_found", "subtitle track not found")
		default:
			writeError(w, http.StatusInternalServerError, "subtitle_error", "failed to extract subtitle track")
		}
		return
	}

	f, err := os.Open(vttPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "subtitle_error", "failed to open subtitle track")
		return
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "subtitle_error", "failed to stat subtitle track")
		return
	}

	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", rf.etag)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeContent(w, r, rawTrack, stat.ModTime(), f)
}

func (s *Server) handleFilePreview(w http.ResponseWriter, r *http.Request) {
	rf, ok := s.resolveMediaFile(w, r)
	if !ok {
		return
	}
	if rf.rec.MediaType != "image" {
		writeError(w, http.StatusNotFound, "preview_unavailable", "image preview not available for this file")
		return
	}

	if s.media != nil && s.media.FFmpegAvailable() {
		previewPath, err := s.media.GetImagePreview(r.Context(), rf.rec, rf.safePath, rf.etag)
		if err == nil {
			pf, openErr := os.Open(previewPath)
			if openErr == nil {
				defer pf.Close()
				if pStat, statErr := pf.Stat(); statErr == nil {
					w.Header().Set("Content-Type", "image/webp")
					w.Header().Set("X-Content-Type-Options", "nosniff")
					w.Header().Set("ETag", rf.etag)
					w.Header().Set("Cache-Control", "public, max-age=86400")
					http.ServeContent(w, r, rf.rec.ID+".webp", pStat.ModTime(), pf)
					return
				}
			}
		}
	}

	if !catalog.IsInlineAllowed(rf.rec.MimeType) {
		writeError(w, http.StatusNotFound, "preview_unavailable", "image preview unavailable without ffmpeg")
		return
	}

	orig, err := os.Open(rf.safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file is unavailable")
		return
	}
	defer orig.Close()
	stat, err := orig.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "preview_error", "failed to stat image")
		return
	}

	w.Header().Set("Content-Type", rf.rec.MimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", rf.etag)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, rf.rec.Name, stat.ModTime(), orig)
}
