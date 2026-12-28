package tray

import (
	"context"
	"testing"
	"time"
)

func TestTooltipAndPowerLabels(t *testing.T) {
	if got := TooltipText(State{Domain: "nerv-hq", HostOnline: true}); got != "HostShare — nerv-hq (Online)" {
		t.Fatalf("unexpected online tooltip: %q", got)
	}
	if got := TooltipText(State{Domain: "", HostOnline: false}); got != "HostShare — HostShare (Offline)" {
		t.Fatalf("unexpected offline tooltip: %q", got)
	}
	if PowerMenuLabel(true) != "Go Offline" {
		t.Fatalf("expected Go Offline when online")
	}
	if PowerMenuLabel(false) != "Come Online" {
		t.Fatalf("expected Come Online when offline")
	}
}

func TestOpenLocalConsoleURLRejectsNonLoopback(t *testing.T) {
	for _, bad := range []string{
		"http://example.com:8081",
		"file:///C:/Windows/System32/calc.exe",
		"javascript:alert(1)",
		"http://192.168.1.10:8081",
	} {
		if err := OpenLocalConsoleURL(bad); err == nil {
			t.Fatalf("expected error for non-loopback/invalid URL %q", bad)
		}
	}
}

func TestHeadlessAdapterRunAndClose(t *testing.T) {
	adapter := New(true, State{HostOnline: true, Domain: "ci-host"}, Callbacks{})
	adapter.UpdateState(State{HostOnline: false, Domain: "ci-host"})

	done := make(chan error, 1)
	go func() {
		done <- adapter.Run(context.Background())
	}()

	adapter.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("headless Run returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("headless adapter did not exit after Close")
	}
}
