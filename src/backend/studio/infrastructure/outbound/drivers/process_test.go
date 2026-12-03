package drivers

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
)

type faultyCancellationTree struct {
	command              *exec.Cmd
	termError, killError error
}

func (*faultyCancellationTree) Attach(*exec.Cmd) error { return nil }
func (t *faultyCancellationTree) Terminate() error     { return t.termError }
func (t *faultyCancellationTree) Kill() error {
	return errors.Join(t.command.Process.Kill(), t.killError)
}
func (*faultyCancellationTree) Close() error { return nil }

func TestProcessLifetimeFixture(t *testing.T) {
	if os.Getenv("SUXUAN_LIFETIME_FIXTURE") == "1" {
		time.Sleep(time.Hour)
	}
}

func TestUserCancellationPreservesIndependentTerminateAndKillErrors(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestProcessLifetimeFixture$")
	command.Env = append(processenv.WithoutManagementTokens(nil), "SUXUAN_LIFETIME_FIXTURE=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	termError, killError := errors.New("independent terminate error"), errors.New("independent kill error")
	tree := &faultyCancellationTree{command: command, termError: termError, killError: killError}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = ownProcessLifetime(ctx, ctx, command, tree)
	if !errors.Is(err, termError) || !errors.Is(err, killError) || command.ProcessState == nil {
		t.Fatalf("cleanup errors swallowed or process not reaped: %v", err)
	}
}
