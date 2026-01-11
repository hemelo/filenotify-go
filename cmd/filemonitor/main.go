package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"log/slog"

	"github.com/hemelo/filenotify/internal/config"
	"github.com/hemelo/filenotify/internal/watcher"
)

func main() {
	// Load Configuration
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

	// Validate Directory
	if _, err := os.Stat(cfg.Dir); os.IsNotExist(err) {
		slog.Error("Diretório não encontrado", slog.String("dir", cfg.Dir))
		os.Exit(1)
	}

	// 1. Setup Signal Handling
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Output Configuration Table
	const padding = 3
	w := tabwriter.NewWriter(os.Stdout, 0, 0, padding, ' ', 0)
	fmt.Fprintln(w, "CONFIGURAÇÃO\tVALOR")
	fmt.Fprintln(w, "------------\t-----")
	fmt.Fprintf(w, "Diretório\t%s\n", cfg.Dir)
	fmt.Fprintf(w, "Intervalo\t%s\n", cfg.Interval)
	fmt.Fprintf(w, "JSON\t%v\n", cfg.JSONOutput)
	fmt.Fprintf(w, "Debug\t%v\n", cfg.Debug)
	fmt.Fprintf(w, "PID\t%d\n", os.Getpid())
	w.Flush()
	fmt.Println("\n(Pressione CTRL+C para sair)")

	// 2. Configure and Create Monitor
	monitorCfg := watcher.Config{
		Dir:      cfg.Dir,
		Interval: cfg.Interval,
	}

	// Uses interface type
	var monitor watcher.Monitor
	monitor = watcher.NewPollingMonitor(monitorCfg)

	// 3. Start Monitoring
	events := monitor.Start(ctx)

	// 4. Consume Events
	for event := range events {
		slog.Info("File changed",
			slog.String("event", string(event.Type)),
			slog.String("file", event.FilePath),
			slog.Int64("size", event.Size),
		)
	}

	slog.Info("Encerrando programa de forma graciosa")
}
