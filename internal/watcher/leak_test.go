package watcher

import (
	"context"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/filter"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestWatcher_Leak(t *testing.T) {
	// 1. Setup Watcher
	ignored, err := filter.NewIgnoreList(t.TempDir())
	if err != nil {
		t.Fatalf("Failed to create ignore list: %v", err)
	}
	cfg := Config{
		Dir:      t.TempDir(),
		Interval: 10 * time.Millisecond,
	}
	w := NewPollingMonitor(cfg, ignored)

	// 2. Start
	ctx, cancel := context.WithCancel(context.Background())
	events := w.Start(ctx)

	// 3. Run briefly
	time.Sleep(50 * time.Millisecond)

	// 4. Cancel
	cancel()

	// 5. Drain channel to allow sender to exit if blocked (polling monitor closes channel on exit)
	for range events {
	}

	// 6. Verify leaks (Implicit via TestMain failure if routines remain)
	// We can also explicit VerifyNone if we wanted per-test strictly,
	// but TestMain is handling the overall suite.
}
