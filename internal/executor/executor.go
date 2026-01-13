package executor

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"sync"
)

// CommandRunner manages the lifecycle of a subprocess.
type CommandRunner struct {
	commandStr   string
	cmd          *exec.Cmd
	mu           sync.Mutex
	platformData any // Holds platform-specific handles (e.g. Job Object on Windows)
}

// NewCommandRunner creates a new CommandRunner.
func NewCommandRunner(commandStr string) *CommandRunner {
	r := &CommandRunner{
		commandStr: commandStr,
	}
	if err := r.initPlatform(); err != nil {
		slog.Error("Failed to initialize platform-specific features", "error", err)
	}
	return r
}

// Restart mechanism: Terminate existing -> Wait -> Start new.
func (r *CommandRunner) Restart(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// 1. Terminate existing process if running
	if r.cmd != nil && r.cmd.Process != nil {
		slog.Debug("Restarting process: Terminating old process...")

		// Platform specific kill logic
		if err := killProcess(r.cmd.Process); err != nil {
			slog.Warn("Failed to kill process gracefully", slog.String("error", err.Error()))
		}

		// Wait for it to actually exit to avoid zombies or port conflicts
		// We ignore the error here because we just killed it, so it will likely return "signal: killed"
		_ = r.cmd.Wait()
		r.cmd = nil
	}

	// 2. Start new process
	slog.Info("Starting command", slog.String("cmd", r.commandStr))

	// Parse command string. Ideally we'd use a shell to parsing args properly,
	// but for simplicity we'll split by space or use shell execution.
	// Using shell execution allows for pipes and complex args.
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		//nolint:gosec // User-defined command execution
		cmd = exec.CommandContext(ctx, "cmd", "/C", r.commandStr)
	} else {
		//nolint:gosec // User-defined command execution
		cmd = exec.CommandContext(ctx, "sh", "-c", r.commandStr)
	}

	// 3. Setup IO Streaming
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to get stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("failed to get stderr pipe: %w", err)
	}

	// Connect pipes to PrefixWriter
	go streamOutput(stdoutPipe, os.Stdout, "[APP] ")
	go streamOutput(stderrPipe, os.Stderr, "[APP] ERR: ")

	// 4. Run
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start command: %w", err)
	}

	// Platform hook (Windows: Assign to Job Object)
	if err := r.assignToJobObject(cmd); err != nil {
		slog.Warn("Failed to assign process to job object", slog.String("error", err.Error()))
		// Don't fail the whole start, just warn
	}

	r.cmd = cmd
	return nil
}

// streamOutput reads from src and writes to dst with a prefix for each line.
func streamOutput(src io.Reader, dst io.Writer, prefix string) {
	scanner := bufio.NewScanner(src)
	for scanner.Scan() {
		_, _ = fmt.Fprintf(dst, "%s%s\n", prefix, scanner.Text())
	}
}
