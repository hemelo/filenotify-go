package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/filter"
)

// Helper to wait for specific event type
func waitForEvent(t *testing.T, events <-chan Event, expectedType EventType, timeout time.Duration) Event {
	t.Helper()
	select {
	case ev, ok := <-events:
		if !ok {
			t.Fatal("Event channel closed unexpectedly")
		}
		if ev.Type != expectedType {
			// Ignore other types? strict?
			// For robustness, if we get unexpected, we might log it.
			// But for strict unit testing, getting WRONG type is usually failure.
			// Unless we expect sequence (Created then Modified).
			t.Fatalf("Expected event type %s, got %s for %s", expectedType, ev.Type, ev.FilePath)
		}
		return ev
	case <-time.After(timeout):
		t.Fatal("Timeout waiting for event: ", expectedType)
		return Event{}
	}
}

func TestPolling_Lifecycle(t *testing.T) {
	// 1. Setup
	tmpDir := t.TempDir()
	ignored, _ := filter.NewIgnoreList(tmpDir) // Empty
	cfg := Config{
		Dir:      tmpDir,
		Interval: 10 * time.Millisecond,
	}
	w := NewPollingMonitor(cfg, ignored)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 2. Start
	events := w.Start(ctx)

	// --- Scenario A: CREATE ---
	fileName := filepath.Join(tmpDir, "lifecycle.txt")
	if err := os.WriteFile(fileName, []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}

	// Expect CREATED
	// Note: PollingMonitor has "Pending" state.
	// Tick 1: Detects new. Sets Pending=Created.
	// Tick 2: Detects stable. Emits Created.
	// So we need > 1 tick. 10ms interval means quick.
	waitForEvent(t, events, EventCreated, 1*time.Second)

	// --- Scenario B: MODIFY ---
	// We need to ensure ModTime changes.
	// Windows/Linux resolution varies. Sleeping 100ms is usually enough for test environments.
	time.Sleep(100 * time.Millisecond)

	if err := os.WriteFile(fileName, []byte("modified content"), 0600); err != nil {
		t.Fatal(err)
	}
	// Need to touch ModTime explicitly if WriteFile was too fast?
	// os.WriteFile updates ModTime.
	// Validating...

	// Expect MODIFIED
	waitForEvent(t, events, EventModified, 1*time.Second)

	// --- Scenario C: DELETE ---
	if err := os.Remove(fileName); err != nil {
		t.Fatal(err)
	}

	// Expect REMOVED
	// Tick 1: Detects missing. But wait, Polling logic:
	// "if entry.LastSeen < currentTick { emit Removed }"
	// This happens in "Sweep" phase.
	// So it should be detected in the very next tick after removal.
	waitForEvent(t, events, EventRemoved, 1*time.Second)
}

func TestPolling_Shutdown(t *testing.T) {
	tmpDir := t.TempDir()
	ignored, _ := filter.NewIgnoreList(tmpDir)
	cfg := Config{
		Dir:      tmpDir,
		Interval: 10 * time.Millisecond,
	}
	w := NewPollingMonitor(cfg, ignored)

	ctx, cancel := context.WithCancel(context.Background())
	events := w.Start(ctx)

	// Verify running
	select {
	case <-events:
	default:
		// Channel open
	}

	// Cancel
	cancel()

	// Verify Channel Closure
	select {
	case _, ok := <-events:
		if ok {
			// If we got an event (unlikely as dir empty), keep reading till close
			// Or loop
			for range events {
			}
		}
		// If !ok, meant closed. Success.
	case <-time.After(1 * time.Second):
		t.Fatal("Timeout waiting for channel closure")
	}
}
