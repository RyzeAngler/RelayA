package provider

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
)

func runProbe(ctx context.Context, command *exec.Cmd) ([]byte, error) {
	command.Cancel = nil
	command.WaitDelay = time.Second
	if err := processcmd.Prepare(command); err != nil {
		return nil, err
	}
	tree, err := newProcessTree(command)
	if err != nil {
		return nil, err
	}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		return nil, errors.Join(err, tree.Close())
	}
	if err := attachStartedProcess(command, tree); err != nil {
		return nil, err
	}
	var killErr error
	killed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { killErr = tree.Kill(); close(killed) })
	waitErr := command.Wait()
	if !stop() {
		<-killed
	} else {
		killErr = tree.Kill()
	}
	if isProcessGone(killErr) {
		killErr = nil
	}
	return output.Bytes(), errors.Join(ctx.Err(), waitErr, killErr, tree.Close())
}
