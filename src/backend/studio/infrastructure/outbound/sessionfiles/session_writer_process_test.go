package sessionfiles

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// OS-owned dispatch locks must exclude a second Studio process and expire
// after an abrupt exit even when the first process cannot run its defers.
func TestDispatchLockAcrossProcessExit(t *testing.T) {
	const helperRoot = "SUXUAN_TEST_DISPATCH_LOCK_ROOT"
	const helperSession = "SUXUAN_TEST_DISPATCH_LOCK_SESSION"
	if root := os.Getenv(helperRoot); root != "" {
		unlock, err := (Store{}).LockDispatch(root, os.Getenv(helperSession))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		fmt.Println("locked")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}

	root, session := t.TempDir(), uuid.NewString()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDispatchLockAcrossProcessExit$")
	child.Env = append(os.Environ(), helperRoot+"="+root, helperSession+"="+session)
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("child lock receipt %q: %v", line, err)
	}
	if release, err := (Store{}).LockDispatch(root, session); !errors.Is(err, chatroom.ErrConflict) {
		if release != nil {
			_ = release()
		}
		t.Fatalf("second writer admitted or wrong error: %v", err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil {
		t.Fatal("child exited normally")
	}
	release, err := (Store{}).LockDispatch(root, session)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}
