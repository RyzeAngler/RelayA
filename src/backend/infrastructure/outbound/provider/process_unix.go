//go:build !windows

package provider

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

type processTree interface {
	Attach(*exec.Cmd) error
	Terminate() error
	Kill() error
	Close() error
}

type unixProcessTree struct {
	pid int
}

func newProcessTree(command *exec.Cmd) (processTree, error) {
	if command.SysProcAttr != nil {
		return nil, errors.New("provider command already has process attributes")
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &unixProcessTree{}, nil
}

func (p *unixProcessTree) Attach(command *exec.Cmd) error {
	if command.Process == nil || command.Process.Pid <= 0 {
		return errors.New("provider command has no process after start")
	}
	p.pid = command.Process.Pid
	return nil
}

func (p *unixProcessTree) Terminate() error {
	return p.signal(syscall.SIGTERM)
}

func (p *unixProcessTree) Kill() error {
	return p.signal(syscall.SIGKILL)
}

func (p *unixProcessTree) signal(signal syscall.Signal) error {
	if p.pid <= 0 {
		return errors.New("provider process tree is not attached")
	}
	if err := syscall.Kill(-p.pid, signal); err != nil {
		return fmt.Errorf("signal provider process group %d: %w", p.pid, err)
	}
	return nil
}

func (p *unixProcessTree) Close() error { return nil }

func isProcessGone(err error) bool {
	return errors.Is(err, syscall.ESRCH)
}

func processAlive(pid int) (bool, error) {
	if pid <= 0 {
		return false, errors.New("provider process ID must be positive")
	}
	if err := syscall.Kill(pid, 0); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		return false, fmt.Errorf("probe provider process %d: %w", pid, err)
	}
	return true, nil
}
