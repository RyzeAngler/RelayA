package gitinspect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// ExcludeSessionArtifacts adds a repository-local rule, including when the
// project is a nested directory or a linked worktree with a shared git dir.
func (*Inspector) ExcludeSessionArtifacts(ctx context.Context, projectRoot string) error {
	prefix, err := run(ctx, projectRoot, "rev-parse", "--show-prefix")
	if errors.Is(err, chatroom.ErrNotGitRepository) {
		return nil
	}
	if err != nil {
		return err
	}
	prefix = strings.TrimSuffix(prefix, "\n")
	if strings.ContainsAny(prefix, "\r\n") {
		return errors.New("project path cannot be represented by a single Git exclude rule")
	}
	escape := strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[")
	rule := "/" + escape.Replace(prefix) + "docs/.suxuan/"
	gitDir, err := run(ctx, projectRoot, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Clean(strings.TrimSuffix(gitDir, "\n")))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir("info", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	target := filepath.Join("info", "exclude")
	info, err := root.Lstat(target)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular Git exclude file")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := root.ReadFile(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.TrimSuffix(line, "\r") == rule {
			return nil
		}
	}
	file, err := root.OpenFile(target, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		rule = "\n" + rule
	}
	_, err = file.WriteString(rule + "\n")
	return errors.Join(err, file.Close())
}
