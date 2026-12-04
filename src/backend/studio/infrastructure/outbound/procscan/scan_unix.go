//go:build unix

package procscan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var psRow = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\d+)\s+(-?\d+)\s+(\S+)\s+(\w+\s+\w+\s+\d+\s+\d+:\d+:\d+\s+\d+)\s+(.+)$`)

func (s *Scanner) platformSnapshot(ctx context.Context) ([]observation, string, error) {
	command := exec.CommandContext(ctx, "ps", "-ww", "-axo", "pid=,ppid=,pgid=,uid=,tty=,lstart=,comm=")
	command.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	output, err := command.Output()
	if err != nil {
		return nil, "", fmt.Errorf("scan local processes: %w", err)
	}
	result := make([]observation, 0)
	for _, line := range strings.Split(string(output), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		item, skip, err := s.readObservation(line)
		if err != nil {
			return nil, "", err
		}
		if !skip {
			result = append(result, item)
		}
	}
	return result, strconv.Itoa(os.Getuid()), nil
}

func (s *Scanner) readObservation(line string) (observation, bool, error) {
	fields := psRow.FindStringSubmatch(line)
	if fields == nil {
		return observation{}, false, fmt.Errorf("invalid process observation: %q", line)
	}
	pid, err := strconv.Atoi(fields[1])
	if err != nil {
		return observation{}, false, err
	}
	parent, err := strconv.Atoi(fields[2])
	if err != nil {
		return observation{}, false, err
	}
	group, err := strconv.Atoi(fields[3])
	if err != nil {
		return observation{}, false, err
	}
	started, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", fields[6], time.Local)
	if err != nil {
		return observation{}, false, err
	}
	executable, err := processExecutable(pid, fields[7])
	if err != nil {
		if skippableProcessError(err) {
			return observation{}, true, nil
		}
		return observation{}, false, err
	}
	return s.enrichIdentity(observation{PID: pid, ParentPID: parent, PGID: group, Owner: fields[4], TTY: fields[5], StartedAt: started, Executable: executable})
}

func (s *Scanner) enrichIdentity(item observation) (observation, bool, error) {
	return s.enrichIdentityUsing(item, processIdentity)
}

func (s *Scanner) enrichIdentityUsing(item observation, inspect func(int) (string, time.Time, []string, error)) (observation, bool, error) {
	candidate := s.isRuntime(item.Executable) || s.match(item) != ""
	if item.Owner != strconv.Itoa(os.Getuid()) || !candidate {
		return item, false, nil
	}
	identity, started, args, err := inspect(item.PID)
	if err != nil {
		if skippableProcessError(err) {
			return observation{}, true, nil
		}
		return observation{}, false, fmt.Errorf("inspect process %d identity: %w", item.PID, err)
	}
	item.Started = identity
	item.Arguments = args
	if !started.IsZero() {
		item.StartedAt = started
	}
	if len(args) > 1 && filepath.IsAbs(args[1]) {
		item.Script, err = filepath.EvalSymlinks(args[1])
		if err != nil {
			if skippableProcessError(err) {
				return observation{}, true, nil
			}
			return observation{}, false, err
		}
	}
	return item, false, nil
}

func skippableProcessError(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EINVAL)
}

func platformTerminate(ctx context.Context, item observation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := syscall.Kill(-item.PID, syscall.SIGTERM); err != nil {
		return fmt.Errorf("terminate confirmed process group: %w", err)
	}
	return waitForProcessGroupExit(ctx, func() error { return syscall.Kill(-item.PID, 0) })
}

func waitForProcessGroupExit(ctx context.Context, probe func() error) error {
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := probe()
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		// Darwin can briefly refuse the group probe after SIGTERM succeeds.
		// Keep observing. Only ESRCH confirms that the entire group is gone.
		if err != nil && !errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("verify confirmed process group exit: %w", err)
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-timer.C:
			return errors.Join(errors.New("confirmed process group exit could not be verified after graceful termination"), err)
		case <-ticker.C:
		}
	}
}
