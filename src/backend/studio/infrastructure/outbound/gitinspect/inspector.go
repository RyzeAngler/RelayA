// Package gitinspect provides read-only, argument-safe Git inspection.
package gitinspect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/projectdir"
)

var ErrNotGitRepository = chatroom.ErrNotGitRepository

type Inspector struct{}

func New() *Inspector { return &Inspector{} }
func (*Inspector) Snapshot(ctx context.Context, root string) (chatroom.GitSnapshot, error) {
	root, err := projectdir.Resolve(root)
	if err != nil {
		return chatroom.GitSnapshot{}, err
	}
	if _, err := run(ctx, root, "rev-parse", "--show-toplevel"); err != nil {
		return chatroom.GitSnapshot{}, err
	}
	branch, err := run(ctx, root, "branch", "--show-current")
	if err != nil {
		return chatroom.GitSnapshot{}, err
	}
	status, err := run(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return chatroom.GitSnapshot{}, err
	}
	files, err := statusPaths(status)
	if err != nil {
		return chatroom.GitSnapshot{}, err
	}
	diff, err := run(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--stat", "--no-renames", "--")
	if err != nil {
		return chatroom.GitSnapshot{}, err
	}
	staged, err := run(ctx, root, "diff", "--cached", "--no-ext-diff", "--no-textconv", "--stat", "--no-renames", "--")
	if err != nil {
		return chatroom.GitSnapshot{}, err
	}
	if staged != "" {
		diff += "\n暂存区：\n" + staged
	}
	return chatroom.GitSnapshot{Branch: strings.TrimSpace(branch), ChangedFiles: files, DiffStat: strings.TrimSpace(diff)}, nil
}
func (*Inspector) CanonicalPath(root, input string) (string, error) {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	candidate := input
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(canonicalRoot, candidate)
	}
	candidate = filepath.Clean(candidate)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		// A newly created or deleted file still needs canonical existing parents.
		parent := filepath.Dir(candidate)
		tail := []string{filepath.Base(candidate)}
		for {
			resolved, err = filepath.EvalSymlinks(parent)
			if err == nil {
				for i := len(tail) - 1; i >= 0; i-- {
					resolved = filepath.Join(resolved, tail[i])
				}
				break
			}
			if !errors.Is(err, os.ErrNotExist) || parent == filepath.Dir(parent) {
				return "", err
			}
			tail = append(tail, filepath.Base(parent))
			parent = filepath.Dir(parent)
		}
	}
	if !strings.EqualFold(filepath.VolumeName(canonicalRoot), filepath.VolumeName(resolved)) {
		return "", nil
	}
	relative, err := filepath.Rel(canonicalRoot, resolved)
	if err != nil {
		return "", err
	}
	if relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", nil
	}
	return filepath.ToSlash(relative), nil
}
func run(ctx context.Context, root string, args ...string) (string, error) {
	command := gitCommand(ctx, root, args)
	output, err := command.CombinedOutput()
	if err != nil {
		diagnostic := strings.TrimSpace(string(output))
		var exit *exec.ExitError
		if args[0] == "rev-parse" && errors.As(err, &exit) && exit.ExitCode() == 128 &&
			strings.HasPrefix(diagnostic, "fatal: not a git repository (") {
			return "", ErrNotGitRepository
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, diagnostic)
	}
	return string(output), nil
}

func gitCommand(ctx context.Context, root string, args []string) *exec.Cmd {
	command := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks"}, args...)...)
	command.Dir = root
	for _, item := range command.Environ() {
		key, _, _ := strings.Cut(item, "=")
		switch strings.ToUpper(key) {
		case "LC_ALL", "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_CEILING_DIRECTORIES":
		default:
			command.Env = append(command.Env, item)
		}
	}
	command.Env = append(command.Env, "LC_ALL=C")
	return command
}
func statusPaths(raw string) ([]string, error) {
	records := strings.Split(raw, "\x00")
	set := make(map[string]bool)
	for index := 0; index < len(records); index++ {
		record := records[index]
		if record == "" {
			continue
		}
		if len(record) < 4 {
			return nil, errors.New("invalid Git porcelain status")
		}
		set[filepath.ToSlash(record[3:])] = true
		if record[0] == 'R' || record[0] == 'C' || record[1] == 'R' || record[1] == 'C' {
			index++
			if index >= len(records) || records[index] == "" {
				return nil, errors.New("truncated Git rename status")
			}
			set[filepath.ToSlash(records[index])] = true
		}
	}
	files := make([]string, 0, len(set))
	for file := range set {
		files = append(files, file)
	}
	sort.Strings(files)
	return files, nil
}
