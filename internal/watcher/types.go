package watcher

import (
	"context"
	"time"
)

// Monitor defines the interface for file monitoring.
type Monitor interface {
	Start(ctx context.Context) <-chan Event
}

// Config holds configuration for the monitor.
type Config struct {
	Dir      string
	Interval time.Duration
}

// EventType defines the type of file event
type EventType string

const (
	EventCreated  EventType = "CRIADO"
	EventModified EventType = "MODIFICADO"
	EventRemoved  EventType = "REMOVIDO"
)

// Event represents a file system event
type Event struct {
	Type     EventType
	FilePath string
	Size     int64
	Time     time.Time
}

// FileEntry stores file metadata and the last tick it was seen
type FileEntry struct {
	ModTime   time.Time
	Size      int64
	LastSeen  int64
	PendingOp EventType // Stores a pending event (Created/Modified) waiting for stability
}

// FileMap stores file state: Path -> FileEntry
type FileMap map[string]FileEntry
