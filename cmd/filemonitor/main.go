package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"log/slog"

	"time"

	"github.com/hemelo/filenotify/internal/config"
	"github.com/hemelo/filenotify/internal/executor"
	"github.com/hemelo/filenotify/internal/notifier"
	"github.com/hemelo/filenotify/internal/uploader"
	"github.com/hemelo/filenotify/internal/watcher"
)

func main() {
	cfg := config.Load()

	// Logger Setup
	var handler slog.Handler
	opts := &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}
	if cfg.Debug {
		opts.Level = slog.LevelDebug
	}

	if cfg.JSONOutput {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)

	if _, err := os.Stat(cfg.Dir); os.IsNotExist(err) {
		slog.Error("Directory not found", slog.String("dir", cfg.Dir))
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	const padding = 3
	w := tabwriter.NewWriter(os.Stdout, 0, 0, padding, ' ', 0)
	fmt.Fprintln(w, "CONFIGURATION\tVALUE")
	fmt.Fprintln(w, "-------------\t-----")
	fmt.Fprintf(w, "Directory\t%s\n", cfg.Dir)
	fmt.Fprintf(w, "Interval\t%s\n", cfg.Interval)
	fmt.Fprintf(w, "JSON\t%v\n", cfg.JSONOutput)
	fmt.Fprintf(w, "Debug\t%v\n", cfg.Debug)
	fmt.Fprintf(w, "Exec\t%s\n", cfg.ExecCommand)
	fmt.Fprintf(w, "PID\t%d\n", os.Getpid())
	w.Flush()
	fmt.Println("\n(Press CTRL+C to quit)")

	// Initialize Task Runner
	var runner *executor.CommandRunner
	if cfg.ExecCommand != "" {
		runner = executor.NewCommandRunner(cfg.ExecCommand)
		// Start immediately
		go func() {
			if err := runner.Restart(ctx); err != nil {
				slog.Error("Failed to start initial command", slog.String("error", err.Error()))
			}
		}()
	}

	monitorCfg := watcher.Config{
		Dir:      cfg.Dir,
		Interval: cfg.Interval,
	}

	var notify notifier.Notifier
	if cfg.WebhookURL != "" {
		slog.Info("Webhook notification enabled", slog.String("url", cfg.WebhookURL))
		// Buffer size of 100 to allow some burstiness without blocking
		notify = notifier.NewWebhookNotifier(cfg.WebhookURL, 100)
		notify.Start(ctx)
	}

	var s3Uploader *uploader.S3Uploader
	if cfg.S3Bucket != "" {
		s3Cfg := uploader.S3Config{
			Bucket:      cfg.S3Bucket,
			Region:      cfg.S3Region,
			Endpoint:    cfg.S3Endpoint,
			BaseDir:     cfg.Dir,
			WorkerCount: 5,
		}
		var err error
		s3Uploader, err = uploader.NewS3Uploader(ctx, s3Cfg)
		if err != nil {
			slog.Error("Failed to initialize S3 Uploader", slog.String("error", err.Error()))
			os.Exit(1)
		}
		s3Uploader.Start(ctx)
		slog.Info("S3 Uploader started",
			slog.String("bucket", cfg.S3Bucket),
			slog.String("region", cfg.S3Region),
			slog.String("endpoint", cfg.S3Endpoint))
	}

	var monitor watcher.Monitor
	monitor = watcher.NewPollingMonitor(monitorCfg)

	events := monitor.Start(ctx)

	var debounceTimer *time.Timer
	debounceDuration := 500 * time.Millisecond

	for {
		select {
		case <-ctx.Done():
			// Exit loop
			goto Shutdown
		case event, ok := <-events:
			if !ok {
				goto Shutdown
			}

			slog.Info("File changed",
				slog.String("event", string(event.Type)),
				slog.String("file", event.FilePath),
				slog.Int64("size", event.Size),
			)

			// Webhook Integration
			if notify != nil {
				if err := notify.Send(event); err != nil {
					// Notifier handles its own error logging for full queues.
				}
			}

			// S3 Integration
			if s3Uploader != nil {
				if event.Type == watcher.EventCreated || event.Type == watcher.EventModified {
					s3Uploader.Enqueue(event.FilePath)
				}
			}

			// Task Runner Integration (Debounced)
			if runner != nil {
				if debounceTimer != nil {
					debounceTimer.Stop()
				}
				debounceTimer = time.AfterFunc(debounceDuration, func() {
					slog.Info("Changes detected, restarting application...")
					if err := runner.Restart(ctx); err != nil {
						slog.Error("Failed to restart command", slog.String("error", err.Error()))
					}
				})
			}
		}
	}

Shutdown:

	slog.Info("Gracefully shutting down")
}
