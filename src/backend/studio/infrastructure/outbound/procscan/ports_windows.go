//go:build windows

package procscan

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

func processPorts(ctx context.Context, pid int) ([]int, error) {
	script := fmt.Sprintf(`$ErrorActionPreference='Stop';Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue | Where-Object {$_.OwningProcess -eq %d} | Select-Object -ExpandProperty LocalPort -Unique`, pid)
	output, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil, fmt.Errorf("inspect Windows listening ports: %w", err)
	}
	ports := []int{}
	for _, value := range strings.Fields(string(output)) {
		port, err := strconv.Atoi(value)
		if err != nil {
			return nil, err
		}
		ports = append(ports, port)
	}
	sort.Ints(ports)
	return ports, nil
}
