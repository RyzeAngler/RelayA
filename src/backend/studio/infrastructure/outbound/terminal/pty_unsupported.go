//go:build !darwin && !linux && !windows

package terminal

import (
	"errors"
	"os/exec"

	"github.com/suxuan/suxuan/src/backend/studio/application"
)

func startPlatform(*exec.Cmd, application.TerminalSize) (application.TerminalProcess, error) {
	return nil, errors.New("native terminal is not supported on this platform")
}
