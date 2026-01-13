package watcher_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/watcher"
)

func TestPollingMonitor_IgnoresSymlinks(t *testing.T) {
	// Create temp dir
	tmpDir, err := os.MkdirTemp("", "watcher-symlink-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	// Create a real file
	realFile := filepath.Join(tmpDir, "real_file.txt")
	if err := os.WriteFile(realFile, []byte("data"), 0600); err != nil {
		t.Fatalf("Failed to create real file: %v", err)
	}

	// Create a symlink to the real file
	symlinkFile := filepath.Join(tmpDir, "link_file.txt")
	if err := os.Symlink(realFile, symlinkFile); err != nil {
		t.Skip("Skipping symlink test (symlinks might not be supported on this OS/User): " + err.Error())
	}

	// Setup Monitor
	cfg := watcher.Config{
		Dir:      tmpDir,
		Interval: 100 * time.Millisecond,
	}
	m := watcher.NewPollingMonitor(cfg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events := m.Start(ctx)

	// Wait for a few ticks
	time.Sleep(300 * time.Millisecond)

	// Collect events
	collectedEvents := []watcher.Event{}
	go func() {
		for e := range events {
			collectedEvents = append(collectedEvents, e)
		}
	}()

	// Since we start monitoring AFTER creating files, PollingMonitor usually detects them as "Created"
	// (or existing state, but the implementation logic emits events for existing files dependent on how it manages state -
	// actually looking at the code, it emits nothing for files found in first pass unless they change,
	// OR it might emit them if logic treats them as new.
	// Wait, code says: "New file found. Do NOT emit yet. Wait for stability."
	// Then next tick if stable: emits.

	// So we should see "real_file.txt" being emitted after stabilization.
	// We should NOT see "link_file.txt".

	time.Sleep(500 * time.Millisecond) // Wait sufficiently for multiple polls

	foundReal := false
	foundSymlink := false

	for _, e := range collectedEvents {
		if e.FilePath == realFile {
			foundReal = true
		}
		if e.FilePath == symlinkFile {
			foundSymlink = true
		}
	}

	// Note: The watcher implementation might emit "Created" for items found during first few ticks.
	// Let's modify the file to force an event if detection is lazy.

	// Modify real file
	_ = os.WriteFile(realFile, []byte("updated"), 0600)
	time.Sleep(300 * time.Millisecond)

	for _, e := range collectedEvents {
		if e.FilePath == realFile {
			foundReal = true
		}
		if e.FilePath == symlinkFile {
			foundSymlink = true
		}
	}

	if !foundReal {
		t.Errorf("Sanity check failed: Real file modification was not detected at %s. Watcher might be stalled.", realFile)
	}

	if foundSymlink {
		t.Errorf("Security Error: Symlink was detected/monitored! %s", symlinkFile)
	}
}

func TestPollingMonitor_HostileNames(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("Skipping on CI as filesystem behavior might be restricted")
	}

	tmpDir, err := os.MkdirTemp("", "watcher-hostile")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	// Define hostile names
	// Note: Windows has restrictions (e.g., COM1). Creating those might fail at creation time, which is fine (OS protects us).
	// We want to test names that ARE valid but "weird".
	hostileFiles := []string{
		"normal.txt",
		"space file.txt",
		"emoji_🦄.txt",
		"control_\x01_char.txt", // Control char
		"semi;colon.txt",
	}

	created := make(map[string]bool)

	for _, name := range hostileFiles {
		path := filepath.Join(tmpDir, name)
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			// If OS rejects it, we just skip expecting it
			t.Logf("Could not create hostile file %s: %v", name, err)
		} else {
			created[path] = true
		}
	}

	cfg := watcher.Config{Dir: tmpDir, Interval: 100 * time.Millisecond}
	m := watcher.NewPollingMonitor(cfg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events := m.Start(ctx)

	// Wait for scan
	time.Sleep(500 * time.Millisecond)

	collected := make(map[string]bool)
	timeout := time.After(1 * time.Second)

loop:
	for {
		select {
		case e := <-events:
			collected[e.FilePath] = true
			// Check if we found all created
			allFound := true
			for path := range created {
				if !collected[path] {
					allFound = false
					break
				}
			}
			if allFound {
				break loop
			}
		case <-timeout:
			break loop
		}
	}

	for path := range created {
		if !collected[path] {
			t.Errorf("Failed to detect hostile file: %s", path)
		}
	}
}
