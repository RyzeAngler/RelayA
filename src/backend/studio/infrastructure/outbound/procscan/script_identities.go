package procscan

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// resolveScriptIdentities pairs exact known CLI scripts with real interpreter
// binaries. A process called node with an arbitrary argv never qualifies.
func (s *Scanner) resolveScriptIdentities() error {
	for _, name := range []string{"node", "nodejs", "bun", "deno", "sh", "bash", "python3"} {
		executable, err := exec.LookPath(name)
		if errors.Is(err, exec.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		canonical, err := filepath.EvalSymlinks(executable)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		s.runtimes[canonical] = true
	}
	pi, ok := s.paths["pi"]
	if !ok {
		return nil
	}
	root := filepath.Dir(filepath.Dir(pi))
	version, err := os.ReadFile(filepath.Join(root, "install", "current-version"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	current := strings.TrimSpace(string(version))
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]*$`).MatchString(current) || current == ".." {
		return errors.New("invalid managed Pi release identity")
	}
	release := filepath.Join(root, "install", "releases", current, "node_modules", ".bin", "pi")
	canonical, err := filepath.EvalSymlinks(release)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolve managed Pi release: %w", err)
	}
	s.aliases["pi"] = append(s.aliases["pi"], canonical)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	node := filepath.Join(data, "pi-node", "current", "bin", "node")
	canonical, err = filepath.EvalSymlinks(node)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s.runtimes[canonical] = true
	return nil
}
