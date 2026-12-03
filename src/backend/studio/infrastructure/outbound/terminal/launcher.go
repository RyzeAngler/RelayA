package terminal

import (
	"os/exec"
	"strings"

	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
	"github.com/suxuan/suxuan/src/backend/studio/application"
)

type Launcher struct{}

func (Launcher) Start(spec application.TerminalCommand, size application.TerminalSize) (application.TerminalProcess, error) {
	command := exec.Command(spec.Executable, spec.Args...)
	command.Dir = spec.Directory
	for _, setting := range processenv.WithoutManagementTokens(spec.Environment) {
		key, _, _ := strings.Cut(setting, "=")
		if !strings.EqualFold(key, "TERM") {
			command.Env = append(command.Env, setting)
		}
	}
	command.Env = append(command.Env, "TERM=xterm-256color")
	if err := processcmd.Prepare(command); err != nil {
		return nil, err
	}
	return startPlatform(command, size)
}
