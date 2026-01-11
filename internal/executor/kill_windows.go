package executor

import "os"

// killProcess terminates a process on Windows.
// Windows doesn't handle signals like SIGTERM gracefully in all console apps,
// so we typically use Kill() which maps to TerminateProcess.
func killProcess(p *os.Process) error {
	return p.Kill()
}
