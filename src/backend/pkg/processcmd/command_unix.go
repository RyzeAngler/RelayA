//go:build !windows

package processcmd

import "os/exec"

func preparePlatform(_ *exec.Cmd) error { return nil }
