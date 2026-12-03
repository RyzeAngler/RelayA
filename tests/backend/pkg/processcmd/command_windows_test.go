//go:build windows

package processcmd_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
	"golang.org/x/sys/windows"
)

type echoRecord struct {
	Args  []string
	Input string
}

func init() {
	if len(os.Args) < 2 || os.Args[1] != "--batch-fixture" {
		return
	}
	switch os.Getenv("SUXUAN_BATCH_FIXTURE") {
	case "echo":
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(2)
		}
		if err := json.NewEncoder(os.Stdout).Encode(echoRecord{os.Args[2:], string(input)}); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	case "child":
		time.Sleep(time.Hour)
		os.Exit(0)
	case "spawn":
		child := exec.Command(os.Args[0], "--batch-fixture")
		child.Env = append(os.Environ(), "SUXUAN_BATCH_FIXTURE=child")
		if err := child.Start(); err != nil {
			os.Exit(4)
		}
		data, _ := json.Marshal([]int{os.Getpid(), child.Process.Pid})
		marker := os.Getenv("SUXUAN_BATCH_MARKER")
		if err := os.WriteFile(marker+".tmp", data, 0600); err != nil {
			os.Exit(5)
		}
		if err := os.Rename(marker+".tmp", marker); err != nil {
			os.Exit(6)
		}
		time.Sleep(time.Hour)
		os.Exit(0)
	}
}

func batchFixture(t *testing.T, local bool) string {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "path with spaces")
	if local {
		directory = filepath.Join(directory, "node_modules", ".bin")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(directory, "fixture.cmd")
	// Equivalent to a global npm shim: its last line forwards %* to a native
	// executable. The marker comment also identifies its node/%~dp0 convention.
	contents := "@echo off\r\nrem node npm launcher %~dp0\r\n\"" + executable + "\" --batch-fixture %*\r\n"
	if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func ownedBatch(t *testing.T, command *exec.Cmd) proctree.Tree {
	t.Helper()
	if err := processcmd.Prepare(command); err != nil {
		t.Fatal(err)
	}
	tree, err := proctree.New(command)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tree.Kill()
		if command.Process != nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
		_ = tree.Close()
	})
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestWindowsBatchNpmRoundTripSpecialArgsAndMultilineStdin(t *testing.T) {
	t.Setenv("SUXUAN_BATCH_FIXTURE", "echo")
	t.Setenv("SUXUAN_ESCAPE_PROBE", "must-not-expand")
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprintf("local=%t", local), func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "injected.txt")
			args := []string{"", "space value", `quote"value`, "%SUXUAN_ESCAPE_PROBE%", "!SUXUAN_ESCAPE_PROBE!", "^caret", `a&b|c<d>e`, `"(foo|bar>baz|foz)"`, `x"&echo injected>"` + marker + `"&rem "`, "中文🙂"}
			command := exec.Command(batchFixture(t, local), args...)
			prompt := "normal prompt\nsecond line % ! ^ & \"\n"
			command.Stdin = strings.NewReader(prompt)
			var output bytes.Buffer
			command.Stdout, command.Stderr = &output, &output
			tree := ownedBatch(t, command)
			if err := tree.Attach(command); err != nil {
				t.Fatal(err)
			}
			if err := command.Wait(); err != nil {
				t.Fatalf("batch failed: %v %s", err, output.String())
			}
			var got echoRecord
			if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &got); err != nil {
				t.Fatalf("injected or malformed output: %v %q", err, output.String())
			}
			if !reflect.DeepEqual(got.Args, args) || got.Input != prompt {
				t.Fatalf("batch altered input: %+v wantargs=%q", got, args)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("batch argument executed an injected command")
			}
		})
	}
}

func TestWindowsBatchUsesTrustedInterpreterPreservesAttributesAndRejectsArgvNewline(t *testing.T) {
	t.Setenv("ComSpec", filepath.Join(t.TempDir(), "evil.cmd"))
	t.Setenv("SystemRoot", t.TempDir())
	file := batchFixture(t, false)
	command := exec.Command(file, "safe")
	input := strings.NewReader("multi\nline")
	command.Stdin = input
	attributes := &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	command.SysProcAttr = attributes
	if err := processcmd.Prepare(command); err != nil {
		t.Fatal(err)
	}
	directory, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(command.Path, filepath.Join(directory, "cmd.exe")) || command.Stdin != input || command.SysProcAttr != attributes || !attributes.HideWindow || attributes.CreationFlags != windows.CREATE_NEW_PROCESS_GROUP || len(command.Args) != 0 {
		t.Fatal("batch interpreter trusts environment or overwrites native attributes/stdin")
	}
	for _, arg := range []string{"line\nbreak", "line\rbreak", "nul\x00byte"} {
		if err := processcmd.Prepare(exec.Command(file, arg)); err == nil {
			t.Fatalf("unsafe argv accepted: %q", arg)
		}
	}
}
