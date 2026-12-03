package terminal

import (
	"errors"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var updateConsoleAttribute = windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")

func bindPseudoConsole(attrs *windows.ProcThreadAttributeListContainer, console windows.Handle) error {
	status, _, callErr := updateConsoleAttribute.Call(uintptr(unsafe.Pointer(attrs.List())), 0, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, uintptr(console), unsafe.Sizeof(console), 0, 0)
	runtime.KeepAlive(attrs)
	if status == 0 {
		return callErr
	}
	return nil
}

func startConsoleProcess(command *exec.Cmd, console, job windows.Handle) (windows.Handle, error) {
	executable, err := windows.UTF16PtrFromString(command.Path)
	if err != nil {
		return 0, err
	}
	line := windows.ComposeCommandLine(command.Args)
	if command.SysProcAttr != nil && command.SysProcAttr.CmdLine != "" {
		line = command.SysProcAttr.CmdLine
	}
	commandLine, err := windows.UTF16FromString(line)
	if err != nil {
		return 0, err
	}
	directory, err := windows.UTF16PtrFromString(command.Dir)
	if err != nil {
		return 0, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return 0, err
	}
	defer attrs.Delete()
	if err := bindPseudoConsole(attrs, console); err != nil {
		return 0, err
	}
	startup := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var process windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	environment := terminalEnvironment(command.Env)
	if err := windows.CreateProcess(executable, &commandLine[0], nil, nil, false, flags, &environment[0], directory, &startup.StartupInfo, &process); err != nil {
		return 0, err
	}
	return resumeConsoleProcess(process, job)
}

func resumeConsoleProcess(process windows.ProcessInformation, job windows.Handle) (windows.Handle, error) {
	err := windows.AssignProcessToJobObject(job, process.Process)
	if err == nil {
		_, err = windows.ResumeThread(process.Thread)
	}
	if err = errors.Join(err, windows.CloseHandle(process.Thread)); err != nil {
		return 0, errors.Join(err, windows.TerminateProcess(process.Process, 1), windows.CloseHandle(process.Process))
	}
	return process.Process, nil
}

func terminalEnvironment(environment []string) []uint16 {
	values := append([]string(nil), environment...)
	sort.Slice(values, func(left, right int) bool { return strings.ToUpper(values[left]) < strings.ToUpper(values[right]) })
	return utf16.Encode([]rune(strings.Join(values, "\x00") + "\x00\x00"))
}
