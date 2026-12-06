package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type routingDriver struct {
	StudioDriver
	requests  []agentruntime.TurnRequest
	responses []string
	session   string
}

func (driver *routingDriver) RunTurn(_ context.Context, req agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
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

func TestUnsuitableHostOffersChoiceBeforeRouting(t *testing.T) {
	room := chatroom.Room{ID: "room", HostAgentID: "a"}
	roster := []chatroom.RoomAgent{{ID: "a", AgentType: agentruntime.Codex, DisplayName: "Codex"}}
	for _, test := range []struct {
		name   string
		entry  agentruntime.CatalogEntry
		detail string
	}{
		{"offline", agentruntime.CatalogEntry{AgentType: agentruntime.Codex, Diagnostic: "executable removed"}, "executable removed"},
		{"no read-only support", agentruntime.CatalogEntry{AgentType: agentruntime.Codex, Available: true, Capabilities: agentruntime.AdapterCapabilities{StudioChat: true}}, "只读分工"},
	} {
		t.Run(test.name, func(t *testing.T) {
			events := &hostEvents{}
			service := RoomService{TurnRunner: &TurnRunner{config: RoomServiceConfig{Drivers: catalogHostRegistry{entry: test.entry}, Events: events}}}
			_, err := service.routeWithHost(t.Context(), room, roster, PostMessageRequest{ContentMarkdown: "安排"}, "id")
			if !errors.Is(err, ErrHostRequired) || !strings.Contains(err.Error(), test.detail) || len(events.events) != 0 {
				t.Fatalf("err=%v events=%v", err, events.events)
			}
		})
	}
}

type emptyRuns struct{ RunStore }

func (emptyRuns) ListRuns(context.Context, string, string) ([]chatroom.Run, error) {
	return nil, nil
}

type bindingRecorder struct {
	RoomStore
	bindings []string
}

func (b *bindingRecorder) BindHostSession(_ context.Context, _, _, _, provider string) error {
	b.bindings = append(b.bindings, provider)
	return nil
}

func TestHostRetriesInvalidGraphInIsolatedSession(t *testing.T) {
	room := chatroom.Room{ID: "room", ActiveSessionID: "8fccdb2c-6d38-452c-89de-5e5b9a039098", HostAgentID: "author"}
	members := []chatroom.RoomAgent{{ID: "author", AgentType: agentruntime.Codex, ProviderSessionID: "worker-thread"}}
	members[0].ArtifactDir = "author"
	payload := `{"summary":"分析","work":[{"member":"author","task":"读 README"}]}`
	driver := &routingDriver{responses: []string{"invalid JSON", string(payload)}, session: "host-thread"}
	bindings := &bindingRecorder{}
	service := RoomService{TurnRunner: &TurnRunner{config: RoomServiceConfig{Runs: emptyRuns{}, Rooms: bindings, Projects: testProject{}, Drivers: hostRegistry{driver: driver}}}}
	draft, err := service.routeWithHost(t.Context(), room, members, PostMessageRequest{ContentMarkdown: "分析项目"}, "p1")
	if err != nil || len(draft.Turns) != 1 {
		t.Fatalf("turns=%+v, err=%v", draft.Turns, err)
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
	_, err = service.routeWithHost(t.Context(), room, members, PostMessageRequest{ContentMarkdown: "临时安排", TemporaryHostAgentID: members[0].ID}, "p1")
	if err != nil || len(driver.requests) != 2 || driver.requests[0].ProviderSessionID != "" ||
		driver.requests[1].ProviderSessionID != "one-off-thread" || driver.requests[0].RoomAgentID == first.RoomAgentID ||
		len(bindings.bindings) != 1 {
		t.Fatalf("temporary host leaked: requests=%+v bindings=%v err=%v", driver.requests, bindings.bindings, err)
	}
	room.HostProviderSessionID = ""
	driver.session = "worker-thread"
	driver.responses = []string{string(payload)}
	driver.requests = nil
	_, err = service.routeWithHost(t.Context(), room, members, PostMessageRequest{ContentMarkdown: "任务"}, "p1")
	if !errors.Is(err, ErrHostRouting) || len(bindings.bindings) != 1 {
		t.Fatalf("shared worker session accepted: %v", err)
	}
}

func TestMentionOffsetsFenceAndRouting(t *testing.T) {
	members := []chatroom.RoomAgent{{ID: "a", DisplayName: "同名"}, {ID: "b", DisplayName: "同名"}}
	const input = "@{a:同名} 🐱交给 @{b:同名}\n```ts\n@{missing:ignored}\n```\ncode@example.org"
	tokens, body, err := parseMentions(input, nil, members)
	if err != nil || len(tokens) != 2 || !tokens[0].InLeadingPrefix || tokens[1].InLeadingPrefix || tokens[1].Start != 13 || !strings.HasPrefix(body, "🐱交给") {
		t.Fatalf("mentions=%+v body=%q err=%v", tokens, body, err)
	}
	tokens[1].InLeadingPrefix = true
	if _, _, err := parseMentions(input, tokens, members); !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatal("forged prefix accepted")
	}
	if _, _, err := parseMentions("@{alien:同名} hi", nil, members); !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatal("unknown agent accepted")
	}
}

type testProject struct{ ProjectStore }

func (testProject) GetProject(context.Context, string) (chatroom.Project, error) {
	return chatroom.Project{}, nil
}
