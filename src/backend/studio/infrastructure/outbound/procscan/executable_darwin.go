//go:build darwin

package procscan

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

func processExecutable(_ int, comm string) (string, error) { return filepath.EvalSymlinks(comm) }

func processIdentity(pid int) (string, time.Time, []string, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return "", time.Time{}, nil, unix.ESRCH
		}
		return "", time.Time{}, nil, err
	}
	if info == nil {
		return "", time.Time{}, nil, unix.ESRCH
	}
	start := info.Proc.P_starttime
	started := time.Unix(start.Sec, int64(start.Usec)*1000)
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		current, probeErr := unix.SysctlKinfoProc("kern.proc.pid", pid)
		// Darwin's SZOMB state is 5; an exiting process no longer exposes argv.
		if probeErr == nil && (current == nil || current.Proc.P_stat == 5) {
			return "", time.Time{}, nil, unix.ESRCH
		}
		return "", time.Time{}, nil, fmt.Errorf("read kernel process arguments: %w", errors.Join(err, probeErr))
	}
	if len(raw) < 4 {
		return "", time.Time{}, nil, errors.New("kernel process arguments are unavailable")
	}
	count := int(binary.NativeEndian.Uint32(raw[:4]))
	raw = raw[4:]
	end := bytes.IndexByte(raw, 0)
	if end < 0 || count <= 0 || count > 4096 {
		return "", time.Time{}, nil, errors.New("invalid kernel process arguments")
	}
	raw = bytes.TrimLeft(raw[end:], "\x00")
	args := make([]string, 0, count)
	for range count {
		end = bytes.IndexByte(raw, 0)
		if end < 0 {
			return "", time.Time{}, nil, errors.New("truncated kernel process arguments")
		}
		args = append(args, string(raw[:end]))
		raw = raw[end+1:]
	}
	return strconv.FormatInt(start.Sec, 10) + ":" + strconv.FormatInt(int64(start.Usec), 10), started, args, nil
}
