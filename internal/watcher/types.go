package watcher

import (
	"time"
)

// Config holds configuration for the monitor.
type Config struct {
	Dir      string
	Interval time.Duration
}

// EventType defines the type of file event
type EventType string

const (
	EventCreated  EventType = "CREATED"
	EventModified EventType = "MODIFIED"
	EventRemoved  EventType = "REMOVED"
	EventError    EventType = "ERROR"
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
