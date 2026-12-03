//go:build darwin || linux

package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"golang.org/x/sys/unix"
)

type unixTerminal struct {
	command *exec.Cmd
	master  *os.File
	kill    sync.Once
	killErr error
}

func startPlatform(command *exec.Cmd, size application.TerminalSize) (application.TerminalProcess, error) {
	master, err := pty.StartWithSize(command, windowSize(size))
	if err != nil {
		return nil, err
	}
	return &unixTerminal{command: command, master: master}, nil
}

func windowSize(size application.TerminalSize) *pty.Winsize {
	return &pty.Winsize{Cols: size.Cols, Rows: size.Rows}
}

func (terminal *unixTerminal) Read(buffer []byte) (int, error) {
	length, err := terminal.master.Read(buffer)
	if errors.Is(err, syscall.EIO) {
		err = io.EOF
	}
	return length, err
}

func (terminal *unixTerminal) Write(buffer []byte) (int, error) { return terminal.master.Write(buffer) }

func (terminal *unixTerminal) Resize(size application.TerminalSize) error {
	return pty.Setsize(terminal.master, windowSize(size))
}

func (terminal *unixTerminal) Wait() (int, error) {
	err := terminal.command.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	return terminal.command.ProcessState.ExitCode(), errors.Join(err, terminal.terminate())
}

func (terminal *unixTerminal) Close() error {
	return errors.Join(terminal.terminate(), terminal.master.Close())
}

func (terminal *unixTerminal) terminate() error {
	terminal.kill.Do(func() { terminal.killErr = killTerminalSession(terminal.command.Process.Pid) })
	return terminal.killErr
}

func killTerminalSession(terminalPID int) error {
	var result error
	if err := unix.Kill(-terminalPID, unix.SIGKILL); !errors.Is(err, unix.ESRCH) {
		result = errors.Join(result, err)
	}
	processes, err := processIDs()
	if err != nil {
		return errors.Join(result, err)
	}
	for _, processID := range processes {
		sessionID, err := unix.Getsid(processID)
		if err == nil && sessionID == terminalPID {
			if signalErr := unix.Kill(processID, unix.SIGKILL); !errors.Is(signalErr, unix.ESRCH) {
				result = errors.Join(result, signalErr)
			}
		}
	}
	return result
}
