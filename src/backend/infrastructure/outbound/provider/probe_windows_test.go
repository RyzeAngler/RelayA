//go:build windows

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
)

func init() {
	if len(os.Args) < 2 || os.Args[1] != "--provider-probe-fixture" {
		return
	}
	if os.Getenv("SUXUAN_PROVIDER_PROBE_FIXTURE") == "child" {
		time.Sleep(time.Hour)
		os.Exit(0)
	}
	if os.Getenv("SUXUAN_PROVIDER_PROBE_FIXTURE") != "parent" {
		return
	}
	child := exec.Command(os.Args[0], "--provider-probe-fixture")
	child.Env = append(os.Environ(), "SUXUAN_PROVIDER_PROBE_FIXTURE=child")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		os.Exit(2)
	}
	data, _ := json.Marshal([]int{os.Getpid(), child.Process.Pid})
	marker := os.Getenv("SUXUAN_PROVIDER_PROBE_MARKER")
	if err := os.WriteFile(marker+".tmp", data, 0600); err != nil {
		os.Exit(3)
	}
	if err := os.Rename(marker+".tmp", marker); err != nil {
		os.Exit(4)
	}
	time.Sleep(time.Hour)
	os.Exit(0)
}

func TestWindowsVersionProbeCancellationReapsBatchDescendants(t *testing.T) {
	t.Setenv("SUXUAN_PROVIDER_PROBE_FIXTURE", "parent")
	marker := filepath.Join(t.TempDir(), "probe-pids.json")
	t.Setenv("SUXUAN_PROVIDER_PROBE_MARKER", marker)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(t.TempDir(), "probe with space.cmd")
	contents := "@echo off\r\nrem node npm %~dp0\r\n\"" + executable + "\" --provider-probe-fixture %*\r\n"
	if err := os.WriteFile(shim, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		_, err := runProbe(ctx, exec.CommandContext(ctx, shim, "--version"))
		finished <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Error("probe cleanup did not join its process owner")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	var pids []int
	for {
		if data, err := os.ReadFile(marker); err == nil {
			if err := json.Unmarshal(data, &pids); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("probe did not start actual parent and child")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("probe lost cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled probe waits on inherited descendant output")
	}
	if len(pids) != 2 {
		t.Fatalf("missing probe descendants: %v", pids)
	}
	deadline = time.Now().Add(5 * time.Second)
	for _, pid := range pids {
		for {
			alive, err := proctree.Alive(pid)
			if err != nil {
				t.Fatal(err)
			}
			if !alive {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("probe descendant %d survived cancellation", pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
