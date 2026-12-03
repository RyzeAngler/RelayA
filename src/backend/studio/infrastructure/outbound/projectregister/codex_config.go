package projectregister

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var configMu sync.Mutex

func ensureCodexTrust(ctx context.Context, path, root string) error {
	configMu.Lock()
	defer configMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	path, original, mode, err := readConfig(path)
	if err != nil {
		return err
	}
	next, err := upsertTrust(original, root)
	if err != nil || next == nil {
		return err
	}
	return replaceConfig(ctx, path, original, next, mode)
}

func readConfig(path string) (string, []byte, os.FileMode, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil, 0o600, nil
	}
	if err != nil {
		return path, nil, 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return path, nil, 0, err
		}
		info, err = os.Stat(path)
		if err != nil {
			return path, nil, 0, err
		}
	}
	if !info.Mode().IsRegular() {
		return path, nil, 0, errors.New("configuration is not a regular file")
	}
	data, err := os.ReadFile(path)
	return path, data, info.Mode().Perm(), err
}

func replaceConfig(ctx context.Context, path string, original, updated []byte, mode os.FileMode) (err error) {
	if mode&0o200 == 0 {
		return os.ErrPermission
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".suxuan-codex-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := temp.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			err = errors.Join(err, closeErr)
		}
		if removeErr := os.Remove(temp.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	if err := temp.Chmod(mode); err != nil {
		return err
	}
	if _, err := temp.Write(updated); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	currentPath, current, currentMode, err := readConfig(path)
	if err != nil {
		return err
	}
	if currentPath != path || (original == nil) != (current == nil) || currentMode != mode || !bytes.Equal(original, current) {
		return fmt.Errorf("configuration changed while registering project; retry")
	}
	return os.Rename(temp.Name(), path)
}
