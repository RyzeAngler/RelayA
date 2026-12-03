package projectdir

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func Resolve(root string) (_ string, err error) {
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("project directory must be absolute")
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve project directory: %w", err)
	}
	file, err := os.Open(canonical)
	if err != nil {
		return "", fmt.Errorf("open project directory: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err = file.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read project directory: %w", err)
	}
	if _, err := os.Stat(canonical + string(filepath.Separator) + "."); err != nil {
		return "", fmt.Errorf("access project directory: %w", err)
	}
	return canonical, nil
}
