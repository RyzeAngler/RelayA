//go:build windows

package provider

import (
	"errors"
	"fmt"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processTree interface {
	Attach(*exec.Cmd) error
	Terminate() error
	Kill() error
	Close() error
}

type windowsProcessTree struct {
	job windows.Handle
}

func newProcessTree(_ *exec.Cmd) (processTree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create Windows Job Object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		closeErr := windows.CloseHandle(job)
		return nil, errors.Join(fmt.Errorf("configure Windows Job Object: %w", err), closeErr)
	}
	return &windowsProcessTree{job: job}, nil
}

func (p *windowsProcessTree) Attach(command *exec.Cmd) error {
	if command.Process == nil {
		return errors.New("provider command has no process after start")
	}
	var assignErr error
	if err := command.Process.WithHandle(func(handle uintptr) {
		assignErr = windows.AssignProcessToJobObject(p.job, windows.Handle(handle))
	}); err != nil {
		return fmt.Errorf("get provider process handle: %w", err)
	}
	if assignErr != nil {
		return fmt.Errorf("assign provider process to Windows Job Object: %w", assignErr)
	}
	return nil
}

func (p *windowsProcessTree) Terminate() error {
	if err := windows.TerminateJobObject(p.job, 1); err != nil {
		return fmt.Errorf("terminate Windows Job Object: %w", err)
	}
	return nil
}

func (p *windowsProcessTree) Kill() error { return p.Terminate() }

func (p *windowsProcessTree) Close() error {
	if p.job == 0 {
		return nil
	}
	err := windows.CloseHandle(p.job)
	p.job = 0
	return err
}

func isProcessGone(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_HANDLE)
}

func processAlive(pid int) (bool, error) {
	if pid <= 0 {
		return false, errors.New("provider process ID must be positive")
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return false, nil
		}
		return false, fmt.Errorf("open provider process %d: %w", pid, err)
	}
	if err := windows.CloseHandle(handle); err != nil {
		return false, fmt.Errorf("close provider process %d handle: %w", pid, err)
	}
	return true, nil
}
