package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const (
	throughputWindowBuckets = 20
	throughputBucketDur     = 100 * time.Millisecond
	minThrottleChunkBytes   = 4096
	maxThrottleChunkBytes   = 65536
)

type rateBucket struct {
	slot  int64
	bytes int64
}

// TransferLimiter enforces global Data Plane upload bandwidth caps, max concurrent stream slots,
// and tracks live upload throughput in bytes per second.
type TransferLimiter struct {
	mu            sync.Mutex
	limitBPS      int64
	maxStreams    int
	activeStreams int

	tokens     float64
	lastRefill time.Time

	buckets [throughputWindowBuckets]rateBucket
}

// NewTransferLimiter constructs a TransferLimiter. A limitBPS or maxStreams of 0 means unlimited.
func NewTransferLimiter(limitBPS int64, maxStreams int) *TransferLimiter {
	if limitBPS < 0 {
		limitBPS = 0
	}
	if maxStreams < 0 {
		maxStreams = 0
	}
	tl := &TransferLimiter{
		limitBPS:   limitBPS,
		maxStreams: maxStreams,
		lastRefill: time.Now(),
	}
	tl.tokens = float64(burstCapacity(limitBPS))
	return tl
}

// SetLimitBPS updates the global upload bandwidth limit in bytes/sec (0 = unlimited).
func (t *TransferLimiter) SetLimitBPS(bps int64) {
	if bps < 0 {
		bps = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.limitBPS = bps
	t.lastRefill = time.Now()
	t.tokens = float64(burstCapacity(bps))
}

// LimitBPS returns the configured global upload bandwidth cap in bytes/sec (0 = unlimited).
func (t *TransferLimiter) LimitBPS() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.limitBPS
}

// SetMaxStreams updates the max concurrent stream/download limit (0 = unlimited).
func (t *TransferLimiter) SetMaxStreams(maxStreams int) {
	if maxStreams < 0 {
		maxStreams = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.maxStreams = maxStreams
}

// MaxStreams returns the configured max concurrent stream/download slots (0 = unlimited).
func (t *TransferLimiter) MaxStreams() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.maxStreams
}

// ActiveStreams returns the current number of active Data Plane content transfers.
func (t *TransferLimiter) ActiveStreams() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.activeStreams
}

// TryAcquireStream reserves a concurrent transfer slot if under the configured cap.
func (t *TransferLimiter) TryAcquireStream() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.maxStreams > 0 && t.activeStreams >= t.maxStreams {
		return false
	}
	t.activeStreams++
	return true
}

// ReleaseStream releases a previously acquired concurrent transfer slot.
func (t *TransferLimiter) ReleaseStream() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.activeStreams > 0 {
		t.activeStreams--
	}
}

// Wait blocks until n bytes are permitted under the global upload bandwidth cap or ctx ends.
func (t *TransferLimiter) Wait(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	for {
		t.mu.Lock()
		limit := t.limitBPS
		if limit <= 0 {
			t.mu.Unlock()
			return nil
		}
		now := time.Now()
		elapsed := now.Sub(t.lastRefill).Seconds()
		if elapsed > 0 {
			burst := float64(burstCapacity(limit))
			t.tokens += elapsed * float64(limit)
			if t.tokens > burst {
				t.tokens = burst
			}
			t.lastRefill = now
		}

		need := float64(n)
		if t.tokens >= need {
			t.tokens -= need
			t.mu.Unlock()
			return nil
		}

		deficit := need - t.tokens
		waitDur := time.Duration((deficit / float64(limit)) * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		if waitDur > 250*time.Millisecond {
			// Wake periodically so runtime SetLimitBPS updates take effect promptly.
			waitDur = 250 * time.Millisecond
		}
		t.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// RecordBytes records transferred upload bytes in the sliding-window telemetry meter.
func (t *TransferLimiter) RecordBytes(n int) {
	if n <= 0 {
		return
	}
	slot := time.Now().UnixNano() / int64(throughputBucketDur)
	idx := int(slot % throughputWindowBuckets)
	if idx < 0 {
		idx += throughputWindowBuckets
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.buckets[idx].slot != slot {
		t.buckets[idx] = rateBucket{slot: slot, bytes: int64(n)}
	} else {
		t.buckets[idx].bytes += int64(n)
	}
}

// CurrentUploadBPS returns the rolling upload rate in bytes/sec over the last 2 seconds.
func (t *TransferLimiter) CurrentUploadBPS() int64 {
	nowSlot := time.Now().UnixNano() / int64(throughputBucketDur)
	cutoff := nowSlot - throughputWindowBuckets

	t.mu.Lock()
	defer t.mu.Unlock()
	var total int64
	for i := range t.buckets {
		if t.buckets[i].slot > cutoff && t.buckets[i].slot <= nowSlot {
			total += t.buckets[i].bytes
		}
	}
	windowSec := float64(throughputWindowBuckets) * throughputBucketDur.Seconds()
	return int64(float64(total) / windowSec)
}

// WrapResponseWriter returns an http.ResponseWriter that enforces bandwidth limits and counts bytes.
// It intentionally omits io.ReaderFrom so http.ServeContent cannot bypass throttling via sendfile.
func (t *TransferLimiter) WrapResponseWriter(w http.ResponseWriter, ctx context.Context) http.ResponseWriter {
	return &throttledResponseWriter{
		w:       w,
		ctx:     ctx,
		limiter: t,
	}
}

type throttledResponseWriter struct {
	w       http.ResponseWriter
	ctx     context.Context
	limiter *TransferLimiter
}

func (tw *throttledResponseWriter) Header() http.Header {
	return tw.w.Header()
}

func (tw *throttledResponseWriter) WriteHeader(statusCode int) {
	tw.w.WriteHeader(statusCode)
}

func (tw *throttledResponseWriter) Flush() {
	if f, ok := tw.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (tw *throttledResponseWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	limit := tw.limiter.LimitBPS()
	if limit <= 0 {
		n, err := tw.w.Write(p)
		tw.limiter.RecordBytes(n)
		return n, err
	}

	chunkMax := chunkSizeForLimit(limit)
	written := 0
	for written < len(p) {
		end := written + chunkMax
		if end > len(p) {
			end = len(p)
		}
		chunk := p[written:end]
		if err := tw.limiter.Wait(tw.ctx, len(chunk)); err != nil {
			return written, err
		}
		n, err := tw.w.Write(chunk)
		written += n
		tw.limiter.RecordBytes(n)
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

func burstCapacity(limitBPS int64) int {
	if limitBPS <= 0 {
		return maxThrottleChunkBytes
	}
	// ~100ms burst keeps TTFB low while preserving tight sustained bandwidth accuracy.
	burst := int(limitBPS / 10)
	if burst < minThrottleChunkBytes {
		burst = minThrottleChunkBytes
	}
	if burst > maxThrottleChunkBytes {
		burst = maxThrottleChunkBytes
	}
	return burst
}

func chunkSizeForLimit(limitBPS int64) int {
	// Keep each write <= burstCapacity so Wait never deadlocks requesting more than max burst.
	chunk := burstCapacity(limitBPS) / 2
	if chunk < minThrottleChunkBytes {
		chunk = minThrottleChunkBytes
	}
	if chunk > burstCapacity(limitBPS) {
		chunk = burstCapacity(limitBPS)
	}
	return chunk
}
