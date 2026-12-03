// Package processcmd prepares native commands without changing their stdin.
package processcmd

import (
	"errors"
	"os/exec"
)

// Prepare adds Windows batch-file invocation when needed. Call it after setting
// Dir and Env and before assigning process-tree ownership or starting a command.
func Prepare(command *exec.Cmd) error {
	if command == nil {
		return errors.New("process command is required")
	}
	if command.Err != nil {
		return command.Err
	}
	return preparePlatform(command)
}
