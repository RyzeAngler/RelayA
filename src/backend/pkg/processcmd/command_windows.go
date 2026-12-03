//go:build windows

package processcmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func preparePlatform(command *exec.Cmd) error {
	extension := strings.ToLower(filepath.Ext(command.Path))
	if extension != ".cmd" && extension != ".bat" {
		return nil
	}
	executable := command.Path
	if !filepath.IsAbs(executable) && command.Dir != "" {
		executable = filepath.Join(command.Dir, executable)
	}
	executable, err := filepath.Abs(executable)
	if err != nil {
		return fmt.Errorf("resolve Windows batch executable: %w", err)
	}
	file, err := os.Open(executable)
	if err != nil {
		return fmt.Errorf("read Windows batch launcher: %w", err)
	}
	content, readErr := io.ReadAll(io.LimitReader(file, 64*1024))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return fmt.Errorf("read Windows batch launcher: %w", errors.Join(readErr, closeErr))
	}
	directory, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("locate trusted Windows command interpreter: %w", err)
	}
	interpreter := filepath.Join(directory, "cmd.exe")
	args := command.Args
	if len(args) > 0 {
		args = args[1:]
	}
	line, err := batchCommandLine(interpreter, executable, args, isNpmShim(executable, content))
	if err != nil {
		return err
	}
	if command.SysProcAttr == nil {
		command.SysProcAttr = new(syscall.SysProcAttr)
	}
	command.SysProcAttr.CmdLine = line
	command.Path = interpreter
	command.Args = nil // CmdLine owns quoting; Go must not quote it again.
	return nil
}
