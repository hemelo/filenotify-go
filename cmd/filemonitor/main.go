package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/hemelo/filenotify/internal/config"
	"github.com/hemelo/filenotify/internal/executor"
	"github.com/hemelo/filenotify/internal/filter"
	"github.com/hemelo/filenotify/internal/handler"
	"github.com/hemelo/filenotify/internal/notifier"
	"github.com/hemelo/filenotify/internal/store"
	"github.com/hemelo/filenotify/internal/ui"
	"github.com/hemelo/filenotify/internal/uploader"
	"github.com/hemelo/filenotify/internal/watcher"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if err != nil {
		return fmt.Errorf("error loading config: %w", err)
	}

	_, closeFn, err := setupLogger(cfg)
	if err != nil {
		return fmt.Errorf("failed to setup logger: %w", err)
	}
	defer closeFn()

	if _, err := os.Stat(cfg.Dir); os.IsNotExist(err) {
		slog.Error("Directory not found", slog.String("dir", cfg.Dir))
		return fmt.Errorf("directory not found: %s", cfg.Dir)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Print Configuration (only if headless or debugging, otherwise it messes up TUI init)
	if cfg.Headless {
		printConfig(cfg)
	}

	var runner *executor.CommandRunner
	if cfg.ExecCommand != "" {
		runner = executor.NewCommandRunner(cfg.ExecCommand)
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
		slog.Info("Webhook notification enabled", slog.String("url", notifier.RedactURL(cfg.WebhookURL)))
		// Buffer size of 100 to allow some burstiness without blocking
		notify = notifier.NewWebhookNotifier(cfg.WebhookURL, 100)
		notify.Start(ctx)
	}

	dbPath := "queue.db"
	store, err := store.NewStore(dbPath)
	if err != nil {
		slog.Error("Failed to initialize SQLite store", slog.String("error", err.Error()))
		return fmt.Errorf("failed to initialize SQLite store: %w", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			slog.Error("failed to close store", "error", err)
		}
	}()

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
		s3Uploader, err = uploader.NewS3Uploader(ctx, s3Cfg, store)
		if err != nil {
			slog.Error("Failed to initialize S3 Uploader", slog.String("error", err.Error()))
			return fmt.Errorf("failed to initialize S3 Uploader: %w", err)
		}
		s3Uploader.Start(ctx)
		slog.Info("S3 Uploader started",
			slog.String("bucket", cfg.S3Bucket),
			slog.String("region", cfg.S3Region),
			slog.String("endpoint", notifier.RedactURL(cfg.S3Endpoint)))
	}

	h := handler.NewHandler(notify, s3Uploader, runner)

	ignoreList, err := filter.NewIgnoreList(cfg.Dir)
	if err != nil {
		slog.Warn("Failed to initialize ignore list", slog.String("error", err.Error()))
	}

	monitor := watcher.NewPollingMonitor(monitorCfg, ignoreList)
	events := monitor.Start(ctx)

	if cfg.Headless {
		runHeadless(ctx, events, h)
		return nil
	} else {
		return runTUI(ctx, events, h, cfg.Dir, ignoreList.HasCustomConfig)
	}
}

func setupLogger(cfg *config.AppConfig) (*os.File, func(), error) {
	var output io.Writer = os.Stdout
	var logFile *os.File
	var err error

	// In TUI mode, we MUST write to a file to avoid breaking the UI
	if !cfg.Headless {
		logFile, err = os.OpenFile("app.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to open log file: %w", err)
		}
		output = logFile
	}

	var handler slog.Handler
	opts := &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}
	if cfg.Debug {
		opts.Level = slog.LevelDebug
	}

	if cfg.JSONOutput {
		handler = slog.NewJSONHandler(output, opts)
	} else {
		handler = slog.NewTextHandler(output, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)

	return logFile, func() {
		if logFile != nil {
			if err := logFile.Close(); err != nil {
				slog.Error("failed to close log file", "error", err)
			}
		}
	}, nil
}

func printConfig(cfg *config.AppConfig) {
	const padding = 3
	w := tabwriter.NewWriter(os.Stdout, 0, 0, padding, ' ', 0)
	_, _ = fmt.Fprintln(w, "CONFIGURATION\tVALUE")
	_, _ = fmt.Fprintln(w, "-------------\t-----")
	_, _ = fmt.Fprintf(w, "Directory\t%s\n", cfg.Dir)
	_, _ = fmt.Fprintf(w, "Interval\t%s\n", cfg.Interval)
	_, _ = fmt.Fprintf(w, "JSON\t%v\n", cfg.JSONOutput)
	_, _ = fmt.Fprintf(w, "Debug\t%v\n", cfg.Debug)
	_, _ = fmt.Fprintf(w, "Exec\t%s\n", cfg.ExecCommand)
	_, _ = fmt.Fprintf(w, "Headless\t%v\n", cfg.Headless)
	_, _ = fmt.Fprintf(w, "PID\t%d\n", os.Getpid())
	_ = w.Flush()
	fmt.Println("\n(Press CTRL+C to quit)")
}

func runHeadless(ctx context.Context, events <-chan watcher.Event, h *handler.Handler) {
	slog.Info("Starting in Headless mode")
	for {
		select {
		case <-ctx.Done():
			slog.Info("Gracefully shutting down")
			return
		case event, ok := <-events:
			if !ok {
				slog.Info("Event channel closed")
				return
			}
			h.Handle(ctx, event)
		}
	}
}

func runTUI(ctx context.Context, events <-chan watcher.Event, h *handler.Handler, dir string, hasCustomFilter bool) error {
	// Initialize Bubble Tea Model
	m := ui.NewModel(ctx, events, h, dir, hasCustomFilter)
	p := tea.NewProgram(m)

	if _, err := p.Run(); err != nil {
		slog.Error("Error running TUI", slog.String("error", err.Error()))
		return err
	}
	return nil
}
