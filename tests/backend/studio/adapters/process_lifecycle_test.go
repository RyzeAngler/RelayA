//go:build unix

package adapters_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func gone(t *testing.T, pid int) bool {
	t.Helper()
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return true
	}
	if err != nil {
		t.Fatalf("inspect owned PID %d: %v", pid, err)
	}
	return false
}
func treeReady(t *testing.T, path string) (int, int) {
	t.Helper()
	parent, child := markerPID(t, path, "parent.ready"), markerPID(t, path, "child.ready")
	if parent == child || gone(t, parent) || gone(t, child) {
		t.Fatal("both distinct fixture processes must be alive before cancellation")
	}
	return parent, child
}
func awaitTree(t *testing.T, parent, child int) {
	t.Helper()
	eventually(t, fmt.Sprintf("both owned processes gone (%d,%d)", parent, child), cleanupBudget, func() bool { return gone(t, parent) && gone(t, child) })
}
func TestCancelReapsAdapterTree(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "tree", "1.0.0")
	server := lab.start(t)
	t.Cleanup(func() { mark(t, path, "teardown") })
	ch := addMember(t, server, newRoom(t, server), channelID)
	user := submit(t, server, ch)
	parent, child := treeReady(t, path)
	_ = api[obj](t, server, "POST", "/room-agents/"+ch.member+"/stop-turn", nil, 200)
	awaitTree(t, parent, child)
	result(t, server, ch, user.Seq, "cancelled")
	memberState(t, server, ch, "idle")
	settings(t, path, "normal", "1.0.0")
	user = submit(t, server, ch)
	result(t, server, ch, user.Seq, "completed")
}
func TestStudioShutdownReapsAdapterTree(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "tree", "1.0.0")
	server := lab.start(t)
	t.Cleanup(func() { mark(t, path, "teardown") })
	ch := addMember(t, server, newRoom(t, server), channelID)
	submit(t, server, ch)
	parent, child := treeReady(t, path)
	server.stop(t)
	awaitTree(t, parent, child)
}
func TestHarnessRealNodeTree(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "tree", "1.0.0")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(path, "entry.cjs"))
	cmd.Dir = lab.project
	cmd.Env = []string{"PATH=" + lab.tools, "HOME=" + lab.base}
	cmd.Stdin = strings.NewReader(string(encode(t, obj{"protocol": protocol, "op": "run_turn", "request": obj{"working_dir": lab.project, "room_agent_id": "fixture", "prompt": "offline"}})) + "\n")
	check(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { mark(t, path, "teardown") })
	parent, child := treeReady(t, path)
	if parent != cmd.Process.Pid {
		t.Fatal("parent readiness identifies the wrong process")
	}
	mark(t, path, "teardown")
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(cleanupBudget):
		t.Fatal("fixture did not exit")
	}
	awaitTree(t, parent, child)
}
func TestProbeTimeoutIsIsolated(t *testing.T) {
	lab := newLab(t)
	healthy := install(t, lab.root, "healthy-channel", "normal", "1.0.0")
	server := lab.start(t)
	checkCatalog(t, catalog(t, server, false), healthy, "healthy-channel")
	check(t, os.Remove(filepath.Join(healthy, "observed-probe.json")))
	slow := install(t, lab.root, "slow-channel", "slow-probe", "1.0.0")
	t.Cleanup(func() { mark(t, slow, "teardown") })
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	type response struct {
		inv inventory
		err error
	}
	done := make(chan response, 1)
	go func() {
		reply, err := server.raw(ctx, "POST", "/agents/catalog/refresh", nil, true)
		if err != nil {
			done <- response{err: err}
			return
		}
		defer reply.Body.Close()
		var envelope struct {
			Code *int
			Data inventory
		}
		err = json.NewDecoder(io.LimitReader(reply.Body, 4<<20)).Decode(&envelope)
		if err == nil && (reply.StatusCode != 200 || envelope.Code == nil || *envelope.Code != 0) {
			err = fmt.Errorf("refresh failed: %s", reply.Status)
		}
		done <- response{envelope.Data, err}
	}()
	pid := markerPID(t, slow, "probe.ready")
	eventually(t, "healthy probe ran while stalled probe remained alive", 10*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(healthy, "observed-probe.json"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return err == nil && !gone(t, pid)
	})
	select {
	case response := <-done:
		check(t, response.err)
		if elapsed := time.Since(started); elapsed < 7*time.Second || elapsed > 24*time.Second {
			t.Fatalf("8s probe timeout including cleanup took %s", elapsed)
		}
		row := entry(t, response.inv, "slow-channel")
		diag := strings.ToLower(field[string](t, row, "diagnostic"))
		if field[bool](t, row, "available") || !(strings.Contains(diag, "timeout") || strings.Contains(diag, "timed out") || strings.Contains(diag, "deadline") || strings.Contains(diag, "超时")) {
			t.Fatalf("expected unavailable and timeout diagnostic: %.300s", diag)
		}
		checkCatalog(t, response.inv, healthy, "healthy-channel")
	case <-ctx.Done():
		t.Fatal("refresh blocked beyond deadline")
	}
	eventually(t, "timed-out probe reaped", cleanupBudget, func() bool { return gone(t, pid) })
	ch := addMember(t, server, newRoom(t, server), "healthy-channel")
	user := submit(t, server, ch)
	result(t, server, ch, user.Seq, "completed")
}

// Interrupt Studio while an offline adapter holds the upstream turn. A second
// submission to the same member is claimed and waiting for its worker.
func TestStudioCrashReconcilesRunAndSkipsOnlyItsDependents(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "gate", "1.0.0")
	server := lab.start(t)
	t.Cleanup(func() { mark(t, path, "teardown") })
	ch := addMember(t, server, newRoom(t, server), channelID)
	second := addMember(t, server, ch, channelID)
	base := "/rooms/" + ch.id
	source := "@{" + ch.member + ":Offline member} 写摘要，再交给 @{" + second.member + ":Offline member} 检查文件"
	chain := api[chatroom.Run](t, server, "POST", base+"/runs", obj{"content_markdown": source, "client_submission_id": "chain"}, 200)
	markerPID(t, path, "turn.ready")
	queued := api[chatroom.Run](t, server, "POST", base+"/runs", obj{"content_markdown": "排队", "agent_ids": []string{ch.member}, "client_submission_id": "queued"}, 200)
	history := func() map[string]chatroom.Run {
		runs := api[struct{ Runs []chatroom.Run }](t, server, "GET", base+"/runs", nil, 200).Runs
		result := make(map[string]chatroom.Run)
		for _, run := range runs {
			result[run.ID] = run
		}
		return result
	}
	before := history()
	if before[chain.ID].Turns[0].Status != chatroom.TurnRunning || before[chain.ID].Turns[1].Status != chatroom.TurnPending || before[queued.ID].Turns[0].Status != chatroom.TurnQueued {
		t.Fatalf("unexpected states before crash: %+v", before)
	}
	check(t, server.cmd.Process.Kill())
	select {
	case <-server.done:
		server.stopped = true
	case <-time.After(5 * time.Second):
		t.Fatal("owned Studio daemon failed to exit")
	}
	mark(t, path, "teardown")
	server = lab.start(t)
	after := history()
	a, b, c := after[chain.ID].Turns[0], after[chain.ID].Turns[1], after[queued.ID].Turns[0]
	if a.Status != chatroom.TurnFailed || a.ErrorText != "studio process restarted" || b.Status != chatroom.TurnSkipped || b.BlockedBy != a.ID || b.StartedAt != nil || c.Status != chatroom.TurnFailed || c.ErrorText != "studio process restarted" {
		t.Fatalf("incorrect recovery: %+v", after)
	}
	replies := api[struct{ Messages []message }](t, server, "GET", base+"/messages", nil, 200).Messages
	statuses := map[string]string{}
	for _, m := range replies {
		statuses[m.ID] = m.Status
	}
	for _, turn := range []chatroom.Turn{a, b, c} {
		if statuses[turn.MessageID] != string(turn.Status) {
			t.Fatalf("reply did not converge for turn %+v", turn)
		}
	}
}
