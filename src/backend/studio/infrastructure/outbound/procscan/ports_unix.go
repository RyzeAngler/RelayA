//go:build unix

package procscan

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

func processPorts(ctx context.Context, pid int) ([]int, error) {
	output, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN", "-Fn").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(output) == 0 {
			return []int{}, nil
		}
		return nil, fmt.Errorf("inspect listening ports: %w", err)
	}
	unique := make(map[int]bool)
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.HasPrefix(line, "n") {
			continue
		}
		_, port, err := net.SplitHostPort(strings.TrimPrefix(line, "n"))
		if err != nil {
			return nil, fmt.Errorf("decode listening endpoint: %w", err)
		}
		number, err := strconv.Atoi(port)
		if err != nil {
			return nil, err
		}
		unique[number] = true
	}
	ports := make([]int, 0, len(unique))
	for port := range unique {
		ports = append(ports, port)
	}
	sort.Ints(ports)
	return ports, nil
}
