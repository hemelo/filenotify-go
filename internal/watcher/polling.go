package watcher

import (
	"context"
	"io/fs"
	"log/slog"
	"path/filepath"
	"time"
)

// PollingMonitor implements the Monitor interface using polling.
type PollingMonitor struct {
	cfg Config
}

// NewPollingMonitor creates a new PollingMonitor.
func NewPollingMonitor(cfg Config) Monitor {
	return &PollingMonitor{
		cfg: cfg,
	}
}

// Start begins monitoring the directory.
func (p *PollingMonitor) Start(ctx context.Context) <-chan Event {
	events := make(chan Event, 100)
	go p.poll(ctx, events)
	return events
}

// poll is the internal loop.
func (p *PollingMonitor) poll(ctx context.Context, events chan<- Event) {
	defer close(events)

	// Persistent State Map (Zero-GC optimization)
	fileMap := make(FileMap, 1000)
	var tick int64 = 0

	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick++
			p.syncState(fileMap, tick, events)
		}
	}
}

// syncState performs one polling cycle using the Generation-Mark algorithm.
func (p *PollingMonitor) syncState(fileMap FileMap, currentTick int64, events chan<- Event) {
	slog.Debug("Iniciando ciclo de polling", slog.Int64("tick", currentTick))

	// Phase 1: Mark (Scan & Update)
	err := filepath.WalkDir(p.cfg.Dir, func(path string, d fs.DirEntry, err error) error {
		// Protection: Access Denied (False Deletion)
		if err != nil {
			slog.Warn("Acesso negado", slog.String("path", path), slog.String("error", err.Error()))
			// If we can't access it, but we tracked it before, keep it alive so we don't report it as removed.
			if entry, exists := fileMap[path]; exists {
				entry.LastSeen = currentTick
				fileMap[path] = entry
			}
			return nil // Skip this file/dir but continue walking
		}

		if d.IsDir() {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		entry, exists := fileMap[path]

		if !exists {
			// New file found. Do NOT emit yet. Wait for stability.
			fileMap[path] = FileEntry{
				ModTime:   info.ModTime(),
				Size:      info.Size(),
				LastSeen:  currentTick,
				PendingOp: EventCreated,
			}
		} else {
			// Existing file - Check for changes
			isModified := !info.ModTime().Equal(entry.ModTime) || info.Size() != entry.Size

			if isModified {
				// Update state
				entry.ModTime = info.ModTime()
				entry.Size = info.Size()

				// Identify pending operation
				if entry.PendingOp == "" {
					entry.PendingOp = EventModified
				}
				// If it was already Pending Created, keep it Created.
			} else {
				// Stable (No changes since last tick)
				if entry.PendingOp != "" {
					// Now it is stable, emit the pending event
					events <- Event{
						Type:     entry.PendingOp,
						FilePath: path,
						Size:     entry.Size,
						Time:     info.ModTime(),
					}
					entry.PendingOp = "" // Clear pending
				}
			}

			entry.LastSeen = currentTick
			fileMap[path] = entry
		}

		return nil
	})

	if err != nil {
		slog.Error("Erro no WalkDir", slog.String("error", err.Error()))
	}

	// Phase 2: Sweep (Prune Deleted Files)
	for path, entry := range fileMap {
		if entry.LastSeen < currentTick {
			events <- Event{
				Type:     EventRemoved,
				FilePath: path,
				Size:     entry.Size,
				Time:     time.Now(),
			}
			delete(fileMap, path)
		}
	}
}
