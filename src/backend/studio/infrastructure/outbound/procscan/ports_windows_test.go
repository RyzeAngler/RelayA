//go:build windows

package procscan

import (
	"os"
	"testing"
)

func TestWindowsProcessPortsEmptyIsNotAnError(t *testing.T) {
	ports, err := processPorts(t.Context(), os.Getpid())
	if err != nil || len(ports) != 0 {
		t.Fatalf("a process without listening ports must produce an empty successful result: ports=%v err=%v", ports, err)
	}
}
