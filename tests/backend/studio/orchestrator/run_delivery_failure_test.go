package orchestrator_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestInvalidDeliveryFailsTurnAndSkipsReader(t *testing.T) {
	author := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, req agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		_, output, ok := strings.Cut(req.Prompt, "\n\n交付文件：\n- ")
		if !ok || !filepath.IsLocal(output) {
			return fmt.Errorf("missing assigned output in %q", req.Prompt)
		}
		if err := os.WriteFile(filepath.Join(req.WorkingDir, output), []byte("# 未完成的文档\n"), 0600); err != nil {
			return err
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "writer"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	var readerCalls atomic.Int32
	reader := &fakeDriver{kind: agentruntime.Claude, run: func(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error {
		readerCalls.Add(1)
		return nil
	}}
	f := prepare(t, author, reader)
	task := fmt.Sprintf("@{%s:0} 写接口文档，再交给 @{%s:1} 核验", f.agents[0].ID, f.agents[1].ID)
	run, err := f.o.SubmitRun(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: task, SessionID: f.room.ActiveSessionID})
	if err != nil {
		t.Fatal(err)
	}
	run = awaitRun(t, f, run.ID, "failed")
	a, b := run.Turns[0], run.Turns[1]
	if a.Status != chatroom.TurnFailed || !strings.Contains(a.ErrorText, a.OutputFile) || len(a.Deliveries) != 0 || b.Status != chatroom.TurnSkipped || b.BlockedBy != a.ID || b.StartedAt != nil || readerCalls.Load() != 0 {
		t.Fatalf("invalid file reached reader: %+v", run)
	}
	msg, err := f.messages.MessageByID(t.Context(), f.room.ID, a.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range msg.TraceSteps {
		if event.Type == agentruntime.Completed {
			return
		}
	}
	t.Fatal("the provider never finished; this did not exercise delivery validation")
}
