package handler

import (
	"context"
	"log/slog"
	"time"

	"github.com/hemelo/filenotify/internal/watcher"
)

// Uploader defines the behavior for uploading files.
type Uploader interface {
	Enqueue(filePath string)
}

// Runner defines the behavior for restarting commands.
type Runner interface {
	Restart(ctx context.Context) error
}

// Notifier defines the behavior for sending notifications.
type Notifier interface {
	Send(event watcher.Event) error
}

// Handler encapsulates the application's business logic side effects.
type Handler struct {
	Notifier      Notifier
	Uploader      Uploader
	Runner        Runner
	DebounceTimer *time.Timer
	DebounceTime  time.Duration
}

// NewHandler creates a new handler instance.
func NewHandler(
	n Notifier,
	u Uploader,
	r Runner,
) *Handler {
	return &Handler{
		Notifier:     n,
		Uploader:     u,
		Runner:       r,
		DebounceTime: 500 * time.Millisecond,
	}
}

// Handle processes a single file event.
func (h *Handler) Handle(ctx context.Context, event watcher.Event) {

	slog.Info("File changed",
		slog.String("event", string(event.Type)),
		slog.String("file", event.FilePath),
		slog.Int64("size", event.Size),
	)

	if h.Notifier != nil {
		if err := h.Notifier.Send(event); err != nil {
			// Notifier handles its own error logging for full queues mostly,
			// but we can log dispatch errors here if needed.
			slog.Debug("Failed to dispatch webhook", slog.String("error", err.Error()))
		}
	}

	if h.Uploader != nil {
		if event.Type == watcher.EventCreated || event.Type == watcher.EventModified {
			h.Uploader.Enqueue(event.FilePath)
		}
	}

	if h.Runner != nil {
		if h.DebounceTimer != nil {
			h.DebounceTimer.Stop()
		}
		h.DebounceTimer = time.AfterFunc(h.DebounceTime, func() {
			slog.Info("Changes detected, restarting application...")
			if err := h.Runner.Restart(ctx); err != nil {
				slog.Error("Failed to restart command", slog.String("error", err.Error()))
			}
		})
	}
}
