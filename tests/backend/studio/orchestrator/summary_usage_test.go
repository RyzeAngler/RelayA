package orchestrator_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type summaryObserver struct {
	values []application.TurnObservation
	err    error
}

func (o *summaryObserver) Observe(_ context.Context, value application.TurnObservation) error {
	o.values = append(o.values, value)
	return o.err
}

func TestRolloverSummaryUsageIsObservedUnderPreviousNativeSessionAndIndependentExecution(t *testing.T) {
	for _, telemetryFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "recorded", true: "diagnostic_without_losing_summary"}[telemetryFailure], func(t *testing.T) {
			observer := &summaryObserver{}
			if telemetryFailure {
				observer.err = errors.New("usage database unavailable")
			}
			raw := json.RawMessage(`{"usage":{"input_tokens":4500,"cached_input_tokens":1000,"output_tokens":20}}`)
			driver := &fakeDriver{kind: agentruntime.Codex, readOnly: true, run: func(_ context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
				if request.ProviderSessionID != "previous-native" || !request.NoFileEditHint {
					t.Fatal("summary did not use existing read-only session")
				}
				return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: "turn_aggregate", RawJSON: raw}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "verified handoff"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
			}}
			summary, err := application.NewDriverSummaryGenerator(fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{agentruntime.Codex: driver}}, observer, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			request := application.SummaryRequest{Agent: chatroom.RoomAgent{ID: "agent", AgentType: agentruntime.Codex, ProviderSessionID: "previous-native"}, Project: chatroom.Project{ID: "project"}, Room: chatroom.Room{ID: "room"}, CutoffSeq: 100}
			text, err := summary.GenerateSummary(t.Context(), request)
			if err != nil || text != "verified handoff" {
				t.Fatalf("valid summary lost: %q %v", text, err)
			}
			if len(observer.values) != 3 {
				t.Fatalf("events not observed: %+v", observer.values)
			}
			first := observer.values[0]
			if first.ProviderSessionID != "previous-native" || first.ProjectID != "project" || first.RoomID != "room" || first.RoomAgentID != "agent" || !strings.HasPrefix(first.ExecutionID, "summary/") || first.Event.Type != agentruntime.RawUsage || string(first.Event.RawJSON) != string(raw) {
				t.Fatalf("summary usage not linked correctly: %+v", first)
			}
			if _, err := summary.GenerateSummary(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if observer.values[3].ExecutionID == first.ExecutionID {
				t.Fatal("two summary calls reused execution identity")
			}
		})
	}
}
