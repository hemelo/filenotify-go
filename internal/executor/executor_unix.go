//go:build !windows

package executor

import (
	"os/exec"
)

func (r *CommandRunner) initPlatform() error {
	return nil
}

func (r *CommandRunner) assignToJobObject(cmd *exec.Cmd) error {
	return nil
}
