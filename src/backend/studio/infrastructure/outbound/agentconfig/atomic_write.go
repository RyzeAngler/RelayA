package agentconfig

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func atomicWrite(ctx context.Context, path string, data []byte) (err error) {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create studio agent configuration directory: %w", err)
	}
	file, err := os.CreateTemp(directory, ".agent-config-*.tmp")
	if err != nil {
		return fmt.Errorf("create studio agent configuration temporary file: %w", err)
	}
	name := file.Name()
	defer func() {
		if closeErr := file.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			err = errors.Join(err, closeErr)
		}
		if removeErr := os.Remove(name); removeErr != nil && !os.IsNotExist(removeErr) {
			err = errors.Join(err, removeErr)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		return fmt.Errorf("restrict studio agent configuration: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write studio agent configuration: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync studio agent configuration: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close studio agent configuration: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace studio agent configuration: %w", err)
	}
	return nil
}
