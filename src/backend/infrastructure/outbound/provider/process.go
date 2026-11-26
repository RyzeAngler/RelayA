package provider

import "os/exec"

type processTree interface {
	Attach(*exec.Cmd) error
	Terminate() error
	Kill() error
	Close() error
}
