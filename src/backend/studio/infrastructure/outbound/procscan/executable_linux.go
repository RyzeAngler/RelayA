//go:build linux

package procscan

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

func processExecutable(pid int, _ string) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
}
func processIdentity(pid int) (string, time.Time, []string, error) {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", time.Time{}, nil, err
	}
	end := strings.LastIndexByte(string(stat), ')')
	if end < 0 {
		return "", time.Time{}, nil, errors.New("invalid process stat identity")
	}
	fields := strings.Fields(string(stat)[end+1:])
	if len(fields) < 20 {
		return "", time.Time{}, nil, errors.New("truncated process stat identity")
	}
	args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return "", time.Time{}, nil, err
	}
	parts := bytes.Split(bytes.TrimSuffix(args, []byte{0}), []byte{0})
	result := make([]string, len(parts))
	for i, value := range parts {
		result[i] = string(value)
	}
	return fields[19], time.Time{}, result, nil
}
