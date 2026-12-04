// Package filelock coordinates writers across processes. Process termination
// releases an acquired lock even if the caller cannot run its cleanup.
package filelock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

var ErrBusy = errors.New("file is locked by another process")

func Acquire(dir *os.Root, name string, nonblocking bool) (func() error, error) {
	before, err := dir.Lstat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if before != nil && !before.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid lock file %q", name)
	}
	f, err := openLock(dir, name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || before != nil && !os.SameFile(info, before) {
		return nil, errors.Join(fmt.Errorf("invalid lock file %q", name), err, f.Close())
	}
	if err := lock(f, nonblocking); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return func() error { return errors.Join(unlock(f), f.Close()) }, nil
}
