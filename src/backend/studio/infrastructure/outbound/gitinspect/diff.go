package gitinspect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const maxDiffBytes = 2 * 1024 * 1024

func (i *Inspector) ReadDiff(ctx context.Context, root string) (chatroom.GitDiff, error) {
	snapshot, err := i.Snapshot(ctx, root)
	if errors.Is(err, ErrNotGitRepository) {
		return chatroom.GitDiff{}, nil
	}
	if err != nil {
		return chatroom.GitDiff{}, err
	}
	result := chatroom.GitDiff{IsGitRepo: true, Branch: snapshot.Branch, Status: snapshot.ChangedFiles, Stat: snapshot.DiffStat}
	sections := []struct {
		name string
		args []string
	}{{"工作区", []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--"}}, {"暂存区", []string{"diff", "--cached", "--no-ext-diff", "--no-textconv", "--no-renames", "--"}}}
	var output strings.Builder
	for _, section := range sections {
		value, truncated, err := boundedGitDiff(ctx, root, section.args, maxDiffBytes-output.Len())
		if err != nil {
			return result, err
		}
		if value != "" {
			prefix := "\n" + section.name + "：\n"
			if output.Len()+len(prefix)+len(value) > maxDiffBytes {
				remaining := maxDiffBytes - output.Len() - len(prefix)
				if remaining < 0 {
					remaining = 0
					prefix = ""
				}
				value = truncateUTF8(value, remaining)
				truncated = true
			}
			output.WriteString(prefix)
			output.WriteString(value)
		}
		result.Truncated = result.Truncated || truncated
	}
	result.Diff = output.String()
	return result, nil
}

type limitedDiff struct {
	bytes.Buffer
	limit     int
	truncated bool
}

func (w *limitedDiff) Write(value []byte) (int, error) {
	count := len(value)
	remaining := max(0, w.limit-w.Len())
	if len(value) > remaining {
		value = value[:remaining]
		w.truncated = true
	}
	w.Buffer.Write(value)
	return count, nil
}
func boundedGitDiff(ctx context.Context, root string, args []string, limit int) (string, bool, error) {
	output := &limitedDiff{limit: max(0, limit)}
	diagnostic := &limitedDiff{limit: 16 * 1024}
	command := gitCommand(ctx, root, args)
	command.Stdout, command.Stderr = output, diagnostic
	if err := command.Run(); err != nil {
		return "", false, fmt.Errorf("read Git diff: %w: %s", err, strings.TrimSpace(diagnostic.String()))
	}
	return truncateUTF8(output.String(), output.Len()), output.truncated, nil
}

func truncateUTF8(value string, limit int) string {
	value = value[:min(len(value), max(0, limit))]
	// The byte cap may cut a multi-byte rune. Drop only incomplete trailing
	// bytes; arbitrary invalid file bytes are omitted in this display-only diff.
	for len(value) > 0 {
		r, size := utf8.DecodeLastRuneInString(value)
		if r != utf8.RuneError || size != 1 {
			break
		}
		value = value[:len(value)-1]
	}
	return strings.ToValidUTF8(value, "")
}
