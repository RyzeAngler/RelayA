//go:build unix

package proctree_test

import (
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
)

func TestProcessTreeOwnsCommandGroup(t *testing.T) {
	command := exec.Command("sh", "-c", "sleep 60 & wait")
	tree, err := proctree.New(command)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tree.Close(); err != nil {
			t.Error(err)
		}
	}()
	if command.SysProcAttr == nil || !command.SysProcAttr.Setpgid {
		t.Fatal("missing isolated process group")
	}
	if err := tree.Attach(command); err == nil {
		t.Fatal("attached before Start")
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if err := tree.Attach(command); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tree.Kill(); err != nil && !proctree.IsProcessGone(err) {
			t.Error(err)
		}
	})
	if alive, err := proctree.Alive(command.Process.Pid); err != nil || !alive {
		t.Fatalf("alive=%t err=%v", alive, err)
	}
	if err := tree.Terminate(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("terminated command unexpectedly succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("command group did not terminate")
	}
}

func TestProcessTreeRejectsConflictingAttributesAndInvalidPID(t *testing.T) {
	command := exec.Command("sh")
	command.SysProcAttr = &syscall.SysProcAttr{}
	if _, err := proctree.New(command); err == nil {
		t.Fatal("replaced caller process attributes")
	}
	if _, err := proctree.Alive(0); err == nil {
		t.Fatal("accepted zero process ID")
	}
}
