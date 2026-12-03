//go:build windows

package proctree_test

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
	"golang.org/x/sys/windows"
)

func TestWindowsProcessTreeFixture(t *testing.T) {
	if os.Getenv("SUXUAN_WINDOWS_TREE_FIXTURE") == "1" {
		time.Sleep(time.Hour)
	}
}

func TestWindowsAliveDistinguishesRunningAndExitedRetainedProcess(t *testing.T) {
	if alive, err := proctree.Alive(0); err == nil || alive {
		t.Fatal("invalid PID accepted")
	}
	command := exec.Command(os.Args[0], "-test.run=^TestWindowsProcessTreeFixture$")
	command.Env = append(os.Environ(), "SUXUAN_WINDOWS_TREE_FIXTURE=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	// Retain the kernel process object after Wait so OpenProcess can still
	// succeed. Alive must check its exit code rather than handle availability.
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(command.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if alive, err := proctree.Alive(command.Process.Pid); err != nil || !alive {
		t.Fatalf("running process not alive: %t %v", alive, err)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := command.Wait(); !errors.As(err, &exit) {
		t.Fatalf("expected killed process: %v", err)
	}
	if alive, err := proctree.Alive(command.Process.Pid); err != nil || alive {
		t.Fatalf("exited retained process reported alive: %t %v", alive, err)
	}
}

func TestWindowsJobTreeKillAndClose(t *testing.T) {
	command := exec.Command(os.Args[0], "-test.run=^TestWindowsProcessTreeFixture$")
	command.Env = append(os.Environ(), "SUXUAN_WINDOWS_TREE_FIXTURE=1")
	tree, err := proctree.New(command)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	if err := tree.Attach(command); err != nil {
		t.Fatal(err)
	}
	if err := tree.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := command.Wait(); !errors.As(err, &exit) {
		t.Fatalf("job did not terminate process: %v", err)
	}
	if err := tree.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tree.Close(); err != nil {
		t.Fatalf("close was not idempotent: %v", err)
	}
}
