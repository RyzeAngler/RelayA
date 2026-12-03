package provider

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

type rejectedAttachment struct{ closed bool }

var errRejectedAttachment = errors.New("fixture assignment rejected")

func (*rejectedAttachment) Attach(*exec.Cmd) error { return errRejectedAttachment }
func (*rejectedAttachment) Kill() error            { return errors.New("tree has no process") }
func (*rejectedAttachment) Terminate() error       { return nil }
func (p *rejectedAttachment) Close() error         { p.closed = true; return nil }

func TestProviderAttachFailureKillsUnattachedProcessBeforeWaiting(t *testing.T) {
	if os.Getenv("SUXUAN_ATTACH_FIXTURE") == "1" {
		time.Sleep(time.Hour)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestProviderAttachFailureKillsUnattachedProcessBeforeWaiting$")
	command.Env = append(os.Environ(), "SUXUAN_ATTACH_FIXTURE=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	tree := &rejectedAttachment{}
	done := make(chan error, 1)
	go func() { done <- attachStartedProcess(command, tree) }()
	select {
	case err := <-done:
		if !errors.Is(err, errRejectedAttachment) || !tree.closed || command.ProcessState == nil || command.ProcessState.Success() {
			t.Fatalf("unattached process was not reaped: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Attach failure waited on an unowned live process")
	}
}
