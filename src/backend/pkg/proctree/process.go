// Package proctree manages a child process group or Windows Job Object.
package proctree

import "os/exec"

// Tree owns the lifetime of a command and its descendants. New prepares the
// command before Start; Attach registers the started process.
type Tree interface {
	Attach(*exec.Cmd) error
	Terminate() error
	Kill() error
	Close() error
}
