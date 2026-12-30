package api

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"hostshare/internal/catalog"
)

const (
	// HeaderTransferID correlates sequential chunked Range fetches belonging to one client download.
	HeaderTransferID = "X-HostShare-Transfer-ID"

	defaultAuditDedupTTL     = 5 * time.Minute
	auditDedupSweepThreshold = 256
	maxAuditDedupEntries     = 4096
	maxTransferIDLen         = 64
	probeMaxBytes            = 4096
	probeMinFileSize         = 8192
)

type contentIntent string

const (
	intentDefault  contentIntent = ""
	intentDownload contentIntent = "download"
	intentStream   contentIntent = "stream"
	intentPreview  contentIntent = "preview"
)

func parseContentIntent(r *http.Request) (contentIntent, string) {
	transferID := sanitizeTransferID(r.Header.Get(HeaderTransferID))

	dl := strings.TrimSpace(r.URL.Query().Get("download"))
	if dl == "1" || strings.EqualFold(dl, "true") {
		return intentDownload, transferID
	}

	intent := strings.TrimSpace(r.URL.Query().Get("intent"))
	if strings.EqualFold(intent, "download") {
		return intentDownload, transferID
	}
	if strings.EqualFold(intent, "stream") {
		return intentStream, transferID
	}
	if strings.EqualFold(intent, "preview") {
		return intentPreview, transferID
	}

	if transferID != "" {
		return intentDownload, transferID
	}
	return intentDefault, transferID
}

func classifyTransferEvent(intent contentIntent, mimeType string) string {
	if intent == intentDownload {
		return "download"
	}
	if intent == intentPreview && strings.EqualFold(strings.TrimSpace(mimeType), "application/pdf") {
		return "stream"
	}
	if catalog.IsInlineAllowed(mimeType) {
		return "stream"
	}
	return "download"
}

// isBrowserProbeRange identifies tiny initial byte-range probes (such as Safari's bytes=0-1
// or media container header sniffs like bytes=0-1445) that should not generate audit rows.
func isBrowserProbeRange(rangeHeader string, fileSize int64) bool {
	rng := strings.TrimSpace(rangeHeader)
	if rng == "" || fileSize <= 2 {
		return false
	}
	if len(rng) < 6 || !strings.EqualFold(rng[:6], "bytes=") {
		return false
	}
	spec := strings.TrimSpace(rng[6:])
	if strings.ContainsRune(spec, ',') {
		return false
	}
	dash := strings.IndexByte(spec, '-')
	if dash <= 0 || dash >= len(spec)-1 {
		// Open-ended (bytes=0-) or suffix (bytes=-500) ranges are not tiny probes.
		return false
	}

	start, err1 := strconv.ParseInt(strings.TrimSpace(spec[:dash]), 10, 64)
	end, err2 := strconv.ParseInt(strings.TrimSpace(spec[dash+1:]), 10, 64)
	if err1 != nil || err2 != nil || start != 0 || end < 0 {
		return false
	}
	if end >= fileSize-1 {
		// Request covers the entire file.
		return false
	}

	span := end - start + 1
	if span <= 2 {
		return true
	}
	return span <= probeMaxBytes && fileSize > probeMinFileSize
}

func sanitizeTransferID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(trimmed), maxTransferIDLen))
	for i := 0; i < len(trimmed) && b.Len() < maxTransferIDLen; i++ {
		c := trimmed[i]
		if c >= 0x21 && c <= 0x7e {
			b.WriteByte(c)
		}
	}
	return b.String()
}

type transferAuditKey struct {
	sessionKey string
	fileID     string
	eventType  string
}

type transferAuditEntry struct {
	lastSeen   time.Time
	transferID string
}

// TransferAuditDeduper collapses repeated Range chunks and video seeks for the same
// (session, file, event_type) into a single clean audit entry using a sliding TTL window.
type TransferAuditDeduper struct {
	mu    sync.Mutex
	ttl   time.Duration
	nowFn func() time.Time
	seen  map[transferAuditKey]transferAuditEntry
}

// NewTransferAuditDeduper creates a bounded sliding-window transfer audit deduplicator.
func NewTransferAuditDeduper(ttl time.Duration, nowFn func() time.Time) *TransferAuditDeduper {
	if ttl <= 0 {
		ttl = defaultAuditDedupTTL
	}
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &TransferAuditDeduper{
		ttl:   ttl,
		nowFn: nowFn,
		seen:  make(map[transferAuditKey]transferAuditEntry),
	}
}

// ShouldRecord returns true when a transfer audit row should be emitted, and false when
// the request belongs to an already-logged active transfer/stream window.
func (d *TransferAuditDeduper) ShouldRecord(sessionKey, fileID, eventType, transferID string) bool {
	if d == nil {
		return true
	}
	now := d.nowFn()
	key := transferAuditKey{
		sessionKey: sessionKey,
		fileID:     fileID,
		eventType:  eventType,
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.seen) > auditDedupSweepThreshold {
		for k, v := range d.seen {
			if now.Sub(v.lastSeen) >= d.ttl {
				delete(d.seen, k)
			}
		}
	}

	if prev, ok := d.seen[key]; ok && now.Sub(prev.lastSeen) < d.ttl {
		if transferID != "" && prev.transferID != "" && transferID != prev.transferID {
			d.seen[key] = transferAuditEntry{lastSeen: now, transferID: transferID}
			return true
		}
		prev.lastSeen = now
		if prev.transferID == "" && transferID != "" {
			prev.transferID = transferID
		}
		d.seen[key] = prev
		return false
	}

	if len(d.seen) >= maxAuditDedupEntries {
		var oldestKey transferAuditKey
		var oldestTime time.Time
		first := true
		for k, v := range d.seen {
			if first || v.lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.lastSeen
				first = false
			}
		}
		if !first {
			delete(d.seen, oldestKey)
		}
	}

	d.seen[key] = transferAuditEntry{lastSeen: now, transferID: transferID}
	return true
}

// auditStatusWriter invokes onStatus once with the response's HTTP status code.
type auditStatusWriter struct {
	http.ResponseWriter
	wroteHeader bool
	onStatus    func(statusCode int)
}

func (w *auditStatusWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if w.onStatus != nil {
			w.onStatus(code)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *auditStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *auditStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *auditStatusWriter) finalize() {
	if !w.wroteHeader {
		w.wroteHeader = true
		if w.onStatus != nil {
			w.onStatus(http.StatusOK)
		}
	}
}
