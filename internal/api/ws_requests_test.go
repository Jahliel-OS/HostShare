package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hostshare/internal/api"
)

func TestGracefulShutdownWebSocketNotification(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", 40*time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conns := make([]*websocket.Conn, 2)
	for i := range conns {
		c, _, err := websocket.Dial(ctx, h.wsURL, nil)
		if err != nil {
			t.Fatalf("dial ws client %d: %v", i, err)
		}
		conns[i] = c
		defer c.Close(websocket.StatusNormalClosure, "")
	}

	for i, c := range conns {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("client %d initial Read: %v", i, err)
		}
		var evt api.HostStatusEvent
		if err := json.Unmarshal(data, &evt); err != nil {
			t.Fatalf("client %d unmarshal: %v", i, err)
		}
		if evt.Type != "host_status" || evt.Status != "online" || evt.Domain != "my-host" {
			t.Fatalf("client %d initial event mismatch: %+v", i, evt)
		}
		if _, err := time.Parse(time.RFC3339, evt.Timestamp); err != nil {
			t.Fatalf("client %d invalid RFC3339 timestamp %q: %v", i, evt.Timestamp, err)
		}
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		h.shutdown(t)
	}()

	for i, c := range conns {
		sawShuttingDown := false
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				if !sawShuttingDown {
					t.Fatalf("client %d closed before receiving shutting_down: %v", i, err)
				}
				break
			}
			var evt api.HostStatusEvent
			if err := json.Unmarshal(data, &evt); err != nil {
				t.Fatalf("client %d unmarshal ws frame: %v", i, err)
			}
			if evt.Type == "host_status" && evt.Status == "shutting_down" {
				if evt.Domain != "my-host" {
					t.Fatalf("client %d shutting_down domain=%q, want my-host", i, evt.Domain)
				}
				if _, err := time.Parse(time.RFC3339, evt.Timestamp); err != nil {
					t.Fatalf("client %d invalid shutting_down timestamp: %v", i, err)
				}
				sawShuttingDown = true
			}
		}
	}

	<-shutdownDone
}

func TestOneWayFileRequestsValidationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	validBody := `{"client_name":"  alex\t\u0007 ","message":"  Please share\nInterstellar\u0000 4K!  "}`
	resp, err := http.Post(h.baseURL+"/api/v1/requests", "application/json", strings.NewReader(validBody))
	if err != nil {
		t.Fatalf("POST /api/v1/requests: %v", err)
	}
	var created api.FileRequestDTO
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode created request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}
	if created.ClientName != "alex" || created.Message != "Please share Interstellar 4K!" || created.Status != "pending" {
		t.Fatalf("unexpected sanitized request: %+v", created)
	}

	stored, err := h.store.ListFileRequests(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListFileRequests: %v", err)
	}
	if len(stored) != 1 || stored[0].ID != created.ID || stored[0].Message != created.Message {
		t.Fatalf("stored requests mismatch: %+v", stored)
	}

	cases := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{"exact 280 runes succeeds", fmt.Sprintf(`{"message":%q}`, strings.Repeat("a", 280)), http.StatusCreated},
		{"281 runes rejected", fmt.Sprintf(`{"message":%q}`, strings.Repeat("a", 281)), http.StatusBadRequest},
		{"blank/control-only rejected", `{"message":"  \n\t\u0000 "}`, http.StatusBadRequest},
		{"malformed JSON rejected", `{"message":`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := http.Post(h.baseURL+"/api/v1/requests", "application/json", strings.NewReader(tc.body))
			if err != nil {
				t.Fatalf("POST: %v", err)
			}
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			if r.StatusCode != tc.wantStatus {
				t.Fatalf("got status %d, want %d", r.StatusCode, tc.wantStatus)
			}
		})
	}
}
