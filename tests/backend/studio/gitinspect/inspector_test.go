package gitinspect_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
)

func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	output, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, output)
	}
	return string(output)
}
func TestGitSnapshotReadsTrackedAndUntrackedPathsIncludingSpacesWithoutMutation(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "--quiet")
	tracked := filepath.Join(root, "tracked.txt")
	if err := os.WriteFile(tracked, []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "--", "tracked.txt")
	git(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(tracked, []byte("changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "space file.txt"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before := git(t, root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	snapshot, err := gitinspect.New().Snapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshot.ChangedFiles, []string{"space file.txt", "tracked.txt"}) {
		t.Fatalf("paths corrupted: %q", snapshot.ChangedFiles)
	}
	if !strings.Contains(snapshot.DiffStat, "tracked.txt") {
		t.Fatalf("missing tracked diff: %s", snapshot.DiffStat)
	}
	if after := git(t, root, "status", "--porcelain=v1", "-z", "--untracked-files=all"); after != before {
		t.Fatal("inspection changed repository state")
	}
}
func TestGitCanonicalPathResolvesAliasesAndIgnoresExternalTouches(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	inspector := gitinspect.New()
	for _, value := range []string{"sub/new.txt", "alias/./new.txt", filepath.Join(root, "sub", "new.txt")} {
		canonical, err := inspector.CanonicalPath(root, value)
		if err != nil || canonical != "sub/new.txt" {
			t.Fatalf("canonical %s: %s %v", value, canonical, err)
		}
	}
	for _, value := range []string{"../outside.txt", "escape/new.txt", outside} {
		if canonical, err := inspector.CanonicalPath(root, value); err != nil || canonical != "" {
			t.Fatalf("external touch was not ignored: %s canonical=%q err=%v", value, canonical, err)
		}
	}
}
func TestGitFailureIsReturnedAndEmptyRepositoryRemainsValid(t *testing.T) {
	inspector := gitinspect.New()
	if _, err := inspector.Snapshot(context.Background(), t.TempDir()); err == nil {
		t.Fatal("non-repository failure swallowed")
	}
	root := t.TempDir()
	git(t, root, "init", "--quiet")
	snapshot, err := inspector.Snapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.ChangedFiles) != 0 || snapshot.DiffStat != "" {
		t.Fatalf("fabricated empty repo changes: %+v", snapshot)
	}
}

func TestGitReadDiffSeparatesStagedAndWorkingChangesWithoutExternalHelpers(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "--quiet")
	file := filepath.Join(root, "README.md")
	if err := os.WriteFile(file, []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "--", "README.md")
	git(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(file, []byte("staged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "--", "README.md")
	if err := os.WriteFile(file, []byte("working\n"), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "external-helper-ran")
	helper := filepath.Join(root, "helper.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf unexpected > \""+marker+"\"\ncat \"$1\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitattributes"), []byte("README.md diff=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "config", "diff.fixture.textconv", helper)
	git(t, root, "config", "diff.fixture.command", helper)
	result, err := gitinspect.New().ReadDiff(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if result.Truncated || !strings.Contains(result.Diff, "工作区：") || !strings.Contains(result.Diff, "暂存区：") || !strings.Contains(result.Diff, "+working") || !strings.Contains(result.Diff, "+staged") {
		t.Fatalf("diff sections incorrect: %+v", result)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("read-only Git ran an external helper: %v", err)
	}
}

func TestGitReadDiffTruncatesLargeOutputExplicitly(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "--quiet")
	file := filepath.Join(root, "large.txt")
	if err := os.WriteFile(file, []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "--", "large.txt")
	git(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(file, []byte(strings.Repeat("x", 3*1024*1024)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := gitinspect.New().ReadDiff(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || len(result.Diff) > 2*1024*1024 || !strings.Contains(result.Diff, "+xxx") {
		t.Fatalf("unbounded or falsely complete diff: len=%d truncated=%v", len(result.Diff), result.Truncated)
	}
}
