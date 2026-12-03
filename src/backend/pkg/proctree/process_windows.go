//go:build windows

package proctree

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsProcessTree struct {
	job windows.Handle
}

func New(command *exec.Cmd) (Tree, error) {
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
	if command.SysProcAttr == nil {
		command.SysProcAttr = new(syscall.SysProcAttr)
	}
	// Go's SysProcAttr exposes no startup Job-list attribute. Suspend the
	// initial thread so a shim cannot create children before Job assignment.
	command.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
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
	return resumeInitialThread(uint32(command.Process.Pid))
}

func resumeInitialThread(pid uint32) (result error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("enumerate suspended process thread: %w", err)
	}
	defer func() { result = errors.Join(result, windows.CloseHandle(snapshot)) }()
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return fmt.Errorf("open suspended process thread: %w", err)
		}
		previous, resumeErr := windows.ResumeThread(thread)
		closeErr := windows.CloseHandle(thread)
		if resumeErr != nil || closeErr != nil {
			return fmt.Errorf("resume owned process thread: %w", errors.Join(resumeErr, closeErr))
		}
		if previous != 1 {
			return fmt.Errorf("owned process thread had unexpected suspend count %d", previous)
		}
		return nil
	}
	return fmt.Errorf("find suspended process %d thread: %w", pid, err)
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

func IsProcessGone(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_HANDLE)
}

func Alive(pid int) (bool, error) {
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
	var code uint32
	queryErr := windows.GetExitCodeProcess(handle, &code)
	closeErr := windows.CloseHandle(handle)
	if err := errors.Join(queryErr, closeErr); err != nil {
		return false, fmt.Errorf("query provider process %d exit status: %w", pid, err)
	}
	return code == 259, nil // Windows STILL_ACTIVE.
}
