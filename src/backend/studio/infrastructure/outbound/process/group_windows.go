//go:build windows

package process

func processGroupID(_ int) int { return 0 }
