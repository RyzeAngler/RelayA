package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"golang.org/x/sys/windows"
)

type windowsTerminal struct {
	process, job, console windows.Handle
	input, output         *os.File
	mu                    sync.Mutex
	stop                  sync.Once
	stopErr               error
}

func startPlatform(command *exec.Cmd, size application.TerminalSize) (_ application.TerminalProcess, result error) {
	inputRead, inputWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, inputRead.Close()) }()
	outputRead, outputWrite, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, inputWrite.Close())
	}
	defer func() { result = errors.Join(result, outputWrite.Close()) }()
	terminal := &windowsTerminal{input: inputWrite, output: outputRead}
	defer func() {
		if result != nil {
			result = errors.Join(result, outputRead.Close(), outputWrite.Close(), terminal.Close())
		}
	}()
	if err := windows.CreatePseudoConsole(windowsSize(size), windows.Handle(inputRead.Fd()), windows.Handle(outputWrite.Fd()), 0, &terminal.console); err != nil {
		return nil, err
	}
	terminal.job, err = newTerminalJob()
	if err != nil {
		return nil, err
	}
	terminal.process, err = startConsoleProcess(command, terminal.console, terminal.job)
	if err != nil {
		return nil, err
	}
	return terminal, nil
}

func windowsSize(size application.TerminalSize) windows.Coord {
	return windows.Coord{X: int16(size.Cols), Y: int16(size.Rows)}
}

func (terminal *windowsTerminal) Read(buffer []byte) (int, error) {
	length, err := terminal.output.Read(buffer)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) {
		err = io.EOF
	}
	if err != nil {
		if closeErr := terminal.output.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}
	return length, err
}

func (terminal *windowsTerminal) Write(buffer []byte) (int, error) {
	return terminal.input.Write(buffer)
}

func (terminal *windowsTerminal) Resize(size application.TerminalSize) error {
	terminal.mu.Lock()
	defer terminal.mu.Unlock()
	if terminal.console == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(terminal.console, windowsSize(size))
}

func (terminal *windowsTerminal) Wait() (int, error) {
	_, err := windows.WaitForSingleObject(terminal.process, windows.INFINITE)
	var code uint32
	if err == nil {
		err = windows.GetExitCodeProcess(terminal.process, &code)
	}
	return int(code), errors.Join(err, windows.CloseHandle(terminal.process), terminal.stopConsole())
}

func (terminal *windowsTerminal) Close() error {
	return terminal.stopConsole()
}

func (terminal *windowsTerminal) stopConsole() error {
	terminal.stop.Do(func() {
		terminal.mu.Lock()
		console := terminal.console
		terminal.console = 0
		terminal.mu.Unlock()
		if terminal.job != 0 {
			terminal.stopErr = windows.CloseHandle(terminal.job)
		}
		terminal.stopErr = errors.Join(terminal.stopErr, terminal.input.Close())
		if console != 0 {
			windows.ClosePseudoConsole(console)
		}
	})
	return terminal.stopErr
}

func newTerminalJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		return 0, errors.Join(err, windows.CloseHandle(job))
	}
	return job, nil
}
