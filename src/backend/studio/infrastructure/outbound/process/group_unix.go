//go:build unix

package process

func processGroupID(pid int) int { return pid }
