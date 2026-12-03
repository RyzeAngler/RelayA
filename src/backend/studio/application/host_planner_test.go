package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type planningDriver struct {
	StudioDriver
	requests  []agentruntime.TurnRequest
	responses []string
	session   string
}

func (driver *planningDriver) RunTurn(_ context.Context, req agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	driver.requests = append(driver.requests, req)
	for _, event := range []agentruntime.NormalizedStreamEvent{{Type: agentruntime.SessionStarted, ProviderSessionID: driver.session}, {Type: agentruntime.TextDelta, Text: driver.responses[len(driver.requests)-1]}, {Type: agentruntime.Completed}} {
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}

type hostEvents struct{ events []chatroom.RoomEvent }

func (h *hostEvents) PublishRoomEvent(_ context.Context, event chatroom.RoomEvent) error {
	h.events = append(h.events, event)
	return nil
}

type hostRegistry struct {
	StudioDriverRegistry
	driver StudioDriver
}

func (r hostRegistry) Catalog(context.Context) ([]agentruntime.CatalogEntry, error) {
	return []agentruntime.CatalogEntry{{AgentType: agentruntime.Codex, Available: true, Capabilities: agentruntime.AdapterCapabilities{StudioChat: true, ReadOnly: true}}}, nil
}

func (r hostRegistry) Lookup(agentruntime.AgentType) (StudioDriver, error) { return r.driver, nil }

type catalogHostRegistry struct {
	hostRegistry
	entry agentruntime.CatalogEntry
}

func (r catalogHostRegistry) Catalog(context.Context) ([]agentruntime.CatalogEntry, error) {
	return []agentruntime.CatalogEntry{r.entry}, nil
}

func TestUnsuitableHostOffersChoiceBeforePlanning(t *testing.T) {
	room := chatroom.Room{ID: "room", HostAgentID: "a"}
	roster := []chatroom.RoomAgent{{ID: "a", AgentType: agentruntime.Codex, DisplayName: "Codex"}}
	for _, test := range []struct {
		name   string
		entry  agentruntime.CatalogEntry
		detail string
	}{
		{"offline", agentruntime.CatalogEntry{AgentType: agentruntime.Codex, Diagnostic: "executable removed"}, "executable removed"},
		{"no read-only support", agentruntime.CatalogEntry{AgentType: agentruntime.Codex, Available: true, Capabilities: agentruntime.AdapterCapabilities{StudioChat: true}}, "只读规划"},
	} {
		t.Run(test.name, func(t *testing.T) {
			events := &hostEvents{}
			service := PlanService{drivers: catalogHostRegistry{entry: test.entry}, events: events}
			_, err := service.hostDraft(t.Context(), room, chatroom.Project{}, roster, chatroom.ExecutionPlan{}, "安排", "")
			if !errors.Is(err, ErrHostRequired) || !strings.Contains(err.Error(), test.detail) || len(events.events) != 0 {
				t.Fatalf("err=%v events=%v", err, events.events)
			}
		})
	}
}

type emptyPlans struct{ PlanStore }

func (emptyPlans) ListPlans(context.Context, string, string) ([]chatroom.ExecutionPlan, error) {
	return nil, nil
}

type bindingRecorder struct {
	OrchestrationRooms
	bindings []string
}

func (b *bindingRecorder) BindHostSession(_ context.Context, _, _, _, provider string) error {
	b.bindings = append(b.bindings, provider)
	return nil
}

func TestHostRetriesInvalidGraphInIsolatedSession(t *testing.T) {
	room := chatroom.Room{ID: "room", ActiveSessionID: "sess_1", HostAgentID: "author", MaxHandoffHops: 1}
	members := []chatroom.RoomAgent{{ID: "author", AgentType: agentruntime.Codex, ProviderSessionID: "worker-thread"}}
	node := chatroom.PlanNode{ID: "n1", Title: "分析", AgentID: "author", Role: "analyst", Mode: chatroom.ModeReadOnly, Task: "读 README", DependsOn: []string{}, InputFiles: []string{}, OutputFile: "docs/.suxuan/sess_1/p1-analysis.md"}
	payload, err := json.Marshal(hostDraft{Summary: "分析", Nodes: []chatroom.PlanNode{node}})
	if err != nil {
		t.Fatal(err)
	}
	driver := &planningDriver{responses: []string{"invalid JSON", string(payload)}, session: "host-thread"}
	bindings := &bindingRecorder{}
	events := &hostEvents{}
	plan := chatroom.ExecutionPlan{ID: "p1", ClientSubmissionID: "submission"}
	service := PlanService{events: events, plans: emptyPlans{}, drivers: hostRegistry{driver: driver}, rooms: bindings}
	draft, err := service.hostDraft(t.Context(), room, chatroom.Project{RootPath: t.TempDir()}, members, plan, "分析项目", "")
	if err != nil || len(draft.Nodes) != 1 {
		t.Fatalf("draft=%v err=%v", draft, err)
	}
	if len(events.events) != 1 {
		t.Fatalf("planning events: %+v", events.events)
	}
	event := events.events[0]
	if event.Type != "plan.planning" || event.RoomAgentID != "author" || event.SessionID != room.ActiveSessionID || event.ClientSubmissionID != plan.ClientSubmissionID {
		t.Fatalf("wrong planning event: %+v", event)
	}
	first, second := driver.requests[0], driver.requests[1]
	if !first.NoFileEditHint || first.RoomAgentID == members[0].ID || first.ProviderSessionID != "" || second.ProviderSessionID != "host-thread" || len(bindings.bindings) != 1 {
		t.Fatalf("host binding: %+v, %+v, %+v", first, second, bindings)
	}
	// A one-off assignment starts a private thread even when a default host
	// already has history. Its repair turn may resume that private thread.
	room.HostProviderSessionID = "default-host-thread"
	driver.session = "one-off-thread"
	driver.requests = nil
	_, err = service.hostDraft(t.Context(), room, chatroom.Project{}, members, plan, "临时安排", members[0].ID)
	if err != nil || len(driver.requests) != 2 || driver.requests[0].ProviderSessionID != "" ||
		driver.requests[1].ProviderSessionID != "one-off-thread" || driver.requests[0].RoomAgentID == first.RoomAgentID ||
		len(bindings.bindings) != 1 {
		t.Fatalf("temporary host leaked: requests=%+v bindings=%v err=%v", driver.requests, bindings.bindings, err)
	}
	room.HostProviderSessionID = ""
	driver.session = "worker-thread"
	driver.responses = []string{string(payload)}
	driver.requests = nil
	_, err = service.hostDraft(t.Context(), room, chatroom.Project{}, members, plan, "任务", "")
	if !errors.Is(err, ErrHostPlanning) || len(bindings.bindings) != 1 {
		t.Fatalf("shared worker session accepted: %v", err)
	}
}

func TestMentionOffsetsFenceAndRouting(t *testing.T) {
	members := []chatroom.RoomAgent{{ID: "a", DisplayName: "同名"}, {ID: "b", DisplayName: "同名"}}
	const input = "@{a:同名} 🐱交给 @{b:同名}\n```ts\n@{missing:ignored}\n```\ncode@example.org"
	tokens, body, err := parsePlanMentions(input, nil, members)
	if err != nil || len(tokens) != 2 || !tokens[0].InLeadingPrefix || tokens[1].InLeadingPrefix || tokens[1].Start != 13 || !strings.HasPrefix(body, "🐱交给") {
		t.Fatalf("mentions=%+v body=%q err=%v", tokens, body, err)
	}
	tokens[1].InLeadingPrefix = true
	if _, _, err := parsePlanMentions(input, tokens, members); !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatal("forged prefix accepted")
	}
	if _, _, err := parsePlanMentions("@{alien:同名} hi", nil, members); !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatal("unknown agent accepted")
	}
}
