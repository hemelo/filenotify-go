//go:build !windows

package executor

import (
	"os"
)

// killProcess terminates a process on Unix.
func killProcess(p *os.Process) error {
	return p.Kill() // or p.Signal(syscall.SIGTERM)
}
