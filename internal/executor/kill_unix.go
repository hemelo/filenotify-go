//go:build !windows
// +build !windows

package executor

import (
	"os"
	"syscall"
)

// killProcess terminates a process on Unix-like systems.
// We try to send SIGTERM first to allow graceful shutdown.
func killProcess(p *os.Process) error {
	// Send SIGTERM
	return p.Signal(syscall.SIGTERM)
}
