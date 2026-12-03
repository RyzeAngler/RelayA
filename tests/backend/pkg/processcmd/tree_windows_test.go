//go:build windows

package processcmd_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
	"golang.org/x/sys/windows"
)

func TestWindowsBatchCannotSpawnBeforeJobAttachAndAllDescendantsExit(t *testing.T) {
	t.Setenv("SUXUAN_BATCH_FIXTURE", "spawn")
	marker := filepath.Join(t.TempDir(), "tree.json")
	t.Setenv("SUXUAN_BATCH_MARKER", marker)
	command := exec.Command(batchFixture(t, false))
	tree := ownedBatch(t, command)
	if command.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 {
		t.Fatal("shim is runnable before Job assignment")
	}
	// Intentionally delay assignment after Start: without suspended startup the
	// cmd shim can launch its native child outside Job containment in this gap.
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("shim spawned before Attach: %v", err)
	}
	if err := tree.Attach(command); err != nil {
		t.Fatal(err)
	}
	var pids []int
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(marker); err == nil {
			if err := json.Unmarshal(data, &pids); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("attached shim did not launch its real descendants")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pids) != 2 {
		t.Fatalf("fixture did not create both descendants: %v", pids)
	}
	if err := tree.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	_ = command.Wait()
	for _, pid := range append(pids, command.Process.Pid) {
		for {
			alive, err := proctree.Alive(pid)
			if err != nil {
				t.Fatal(err)
			}
			if !alive {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("owned descendant %d survived Job termination", pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
