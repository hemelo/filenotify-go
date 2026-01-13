//go:build windows

package executor

import (
	"fmt"
	"log/slog"

	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// platformDataWindows holds the Job Object handle.
type platformDataWindows struct {
	jobHandle windows.Handle
}

func (r *CommandRunner) initPlatform() error {
	// Create a Job Object
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("failed to create job object: %w", err)
	}

	// Configure it to kill children on close
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}

	// SetInformationJobObject
	// We need to call windows.SetInformationJobObject
	// The second argument is the class, third is pointer, fourth is size.
	// In x/sys/windows:
	// func SetInformationJobObject(job Handle, JobObjectInfoClass uint32, JobObjectInfo uintptr, JobObjectInfoLength uint32) (err error)

	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), //nolint:gosec // Windows API requires unsafe pointer
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		if closeErr := windows.CloseHandle(job); closeErr != nil {
			slog.Error("Failed to close job handle after error", "error", closeErr)
		}
		return fmt.Errorf("failed to set job object info: %w", err)
	}

	r.platformData = &platformDataWindows{jobHandle: job}
	return nil
}

func (r *CommandRunner) assignToJobObject(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}

	data, ok := r.platformData.(*platformDataWindows)
	if !ok || data == nil {
		return nil // Not initialized or wrong platform
	}

	// Assign process to job
	// Need process handle. os.Process only gives PID on Windows?
	// os.Process in Go stores the handle internally but doesn't expose it easily.
	// HOWEVER, getting a handle from PID is possible.
	// windows.OpenProcess with PROCESS_SET_QUOTA | PROCESS_TERMINATE

	// Wait! cmd.Process on Windows *might* expose handle?
	// No, standard library keeps it private.
	// But we can OpenProcess it.

	//nolint:gosec,g115 // PID fits in uint32 on Windows
	pid := uint32(cmd.Process.Pid)
	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		pid,
	)
	if err != nil {
		return fmt.Errorf("failed to open process handle: %w", err)
	}
	defer func() {
		if err := windows.CloseHandle(procHandle); err != nil {
			slog.Error("failed to close process handle", "error", err)
		}
	}()

	err = windows.AssignProcessToJobObject(data.jobHandle, procHandle)
	if err != nil {
		return fmt.Errorf("failed to assign process to job: %w", err)
	}

	return nil
}
