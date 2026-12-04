package adapters_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type frame struct {
	Type, Text, Name, Error string
	Session                 string          `json:"provider_session_id"`
	UsageKind               string          `json:"usage_kind"`
	Raw                     json.RawMessage `json:"raw_json"`
}
type message struct {
	BodyUnavailable bool `json:"body_unavailable"`
	ID, Status      string
	Seq             int64
	Sender          string  `json:"sender_agent_id"`
	Body            string  `json:"content_markdown"`
	Trace           []frame `json:"trace_steps"`
}
type agent struct {
	ID      string
	Session string                  `json:"provider_session_id"`
	Status  string                  `json:"turn_status"`
	Error   string                  `json:"last_error"`
	Cursor  int64                   `json:"last_synced_seq"`
	Sync    struct{ Status string } `json:"project_sync"`
}
type room struct{ project, id, member string }

func newRoom(t *testing.T, server *daemon) room {
	t.Helper()
	project := api[struct {
		ID  string
		Git *bool `json:"is_git_repo"`
	}](t, server, "POST", "/projects", obj{"root_path": server.project}, 201)
	if project.ID == "" || project.Git == nil || *project.Git {
		t.Fatal("expected ordinary non-Git project")
	}
	data := api[struct{ ID string }](t, server, "POST", "/projects/"+project.ID+"/rooms", obj{"title": "Adapter integration"}, 201)
	if data.ID == "" {
		t.Fatal("missing room ID")
	}
	return room{project: project.ID, id: data.ID}
}
func addMember(t *testing.T, server *daemon, ch room, id string) room {
	t.Helper()
	member := api[agent](t, server, "POST", "/rooms/"+ch.id+"/agents", obj{"agent_type": id, "display_name": "Offline member"}, 201)
	if member.ID == "" || (member.Sync.Status != "cwd_only" && member.Sync.Status != "registered") {
		t.Fatalf("bad membership or project sync: %+v", member)
	}
	ch.member = member.ID
	return ch
}
func submit(t *testing.T, server *daemon, ch room) message {
	t.Helper()
	return submitText(t, server, ch, "Report this offline test turn.")
}
func submitText(t *testing.T, server *daemon, ch room, prompt string) message {
	t.Helper()
	roomPath := "/rooms/" + ch.id
	current := api[struct {
		Room struct {
			SessionID string `json:"active_session_id"`
			NextSeq   int64  `json:"next_seq"`
		}
	}](t, server, "GET", roomPath, nil, 200).Room
	plan := api[struct {
		Source string `json:"source_msg_id"`
	}](t, server, "POST", roomPath+"/plans/draft", obj{"room_id": ch.id, "session_id": current.SessionID, "encoded_text": "@{" + ch.member + ":Offline member} " + prompt, "client_submission_id": unique()}, 200)
	// Use the persisted sequence of the submitted user message as the SSE cursor.
	page := api[struct{ Messages []message }](t, server, "GET", fmt.Sprintf("%s/messages?after_seq=%d", roomPath, max(0, current.NextSeq-1)), nil, 200)
	for _, msg := range page.Messages {
		if msg.ID == plan.Source && msg.Seq > 0 {
			return msg
		}
	}
	t.Fatalf("plan missing source message %q", plan.Source)
	return message{}
}
func result(t *testing.T, server *daemon, ch room, after int64, want string) message {
	t.Helper()
	var reply message
	eventually(t, "terminal agent reply", 30*time.Second, func() bool {
		page := api[struct{ Messages []message }](t, server, "GET", fmt.Sprintf("/rooms/%s/messages?after_seq=%d", ch.id, after), nil, 200)
		for _, msg := range page.Messages {
			if msg.Sender != ch.member || msg.Seq <= after {
				continue
			}
			switch msg.Status {
			case "completed", "cancelled", "failed":
				if msg.Status != want {
					t.Fatalf("message %s: got %s, want %s (last event %s)", msg.ID, msg.Status, want, lastError(msg.Trace))
				}
				reply = msg
				return true
			}
		}
		return false
	})
	return reply
}
func lastError(frames []frame) string {
	for index := len(frames) - 1; index >= 0; index-- {
		if frames[index].Error != "" {
			return tail([]byte(frames[index].Error), 200)
		}
	}
	return ""
}
func memberState(t *testing.T, server *daemon, ch room, status string) agent {
	t.Helper()
	var got agent
	eventually(t, "agent state "+status, 15*time.Second, func() bool {
		page := api[struct{ Agents []agent }](t, server, "GET", "/rooms/"+ch.id+"/agents", nil, 200)
		for _, item := range page.Agents {
			if item.ID == ch.member && item.Status == status {
				got = item
				return true
			}
		}
		return false
	})
	return got
}

type wireEvent struct {
	ID, Type string
	Project  string `json:"project_id"`
	Room     string `json:"room_id"`
	Member   string `json:"room_agent_id"`
	Message  *message
	Frame    *frame `json:"stream_event"`
}
type stream struct {
	scan  *bufio.Scanner
	close func()
}

func subscribe(t *testing.T, server *daemon) *stream {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	resp, err := server.raw(ctx, "GET", "/events", nil, true)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	closeStream := func() { cancel(); _ = resp.Body.Close() }
	t.Cleanup(closeStream)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE: %s %q", resp.Status, resp.Header.Get("Content-Type"))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	return &stream{scanner, closeStream}
}
func (input *stream) next() (wireEvent, error) {
	var kind, id string
	var data []string
	for input.scan.Scan() {
		line := input.scan.Text()
		if line == "" {
			if len(data) == 0 {
				kind, id = "", ""
				continue
			}
			var value wireEvent
			if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &value); err != nil {
				return value, err
			}
			if id == "" || kind == "" || value.Type != kind || value.ID != id {
				return value, fmt.Errorf("SSE header/envelope mismatch: %q %q", kind, id)
			}
			return value, nil
		}
		key, val, _ := strings.Cut(line, ":")
		val = strings.TrimPrefix(val, " ")
		switch key {
		case "event":
			kind = val
		case "id":
			id = val
		case "data":
			data = append(data, val)
		}
	}
	if err := input.scan.Err(); err != nil {
		return wireEvent{}, err
	}
	return wireEvent{}, io.ErrUnexpectedEOF
}
func (input *stream) turn(t *testing.T, ch room, after int64) ([]frame, message) {
	t.Helper()
	var frames []frame
	target := ""
	for {
		event, err := input.next()
		check(t, err)
		if event.Type == "stream_reset" {
			t.Fatal("SSE dropped events")
		}
		if event.Room != ch.id || event.Member != ch.member || event.Message == nil || event.Message.Sender != ch.member || event.Message.Seq <= after {
			continue
		}
		if event.Project != ch.project || event.Message.ID == "" {
			t.Fatal("bad SSE routing")
		}
		if target == "" {
			target = event.Message.ID
		}
		if event.Message.ID != target {
			t.Fatal("interleaved unrelated reply")
		}
		switch event.Type {
		case "stream.event":
			if event.Frame == nil {
				t.Fatal("stream.event without payload")
			}
			frames = append(frames, *event.Frame)
		case "message.updated":
			switch event.Message.Status {
			case "completed", "failed", "cancelled":
				return frames, *event.Message
			}
		}
	}
}

type semantic struct {
	Session, Text string
	Tools         []string
	Usage         []any
	Completed     int
}

func success(t *testing.T, frames []frame) semantic {
	t.Helper()
	var got semantic
	for _, event := range frames {
		switch event.Type {
		case "session_started":
			if event.Session == "" || got.Session != "" && got.Session != event.Session {
				t.Fatal("missing or conflicting session identity")
			}
			got.Session = event.Session
		case "text_delta":
			got.Text += event.Text
		case "tool_step":
			got.Tools = append(got.Tools, event.Name)
		case "raw_usage":
			var raw any
			check(t, json.Unmarshal(event.Raw, &raw))
			if raw == nil {
				t.Fatal("empty raw usage")
			}
			got.Usage = append(got.Usage, raw)
		case "completed":
			got.Completed++
		case "failed", "cancelled":
			t.Fatalf("unexpected terminal event %s", event.Type)
		default:
			continue
		}
		if got.Completed > 0 && event.Type != "completed" {
			t.Fatal("provider event after completion")
		}
	}
	if got.Session == "" || got.Text == "" || len(got.Tools) == 0 || len(got.Usage) == 0 || got.Completed != 1 {
		t.Fatalf("incomplete trace: session=%t text bytes=%d tools=%d usage=%d completed=%d", got.Session != "", len(got.Text), len(got.Tools), len(got.Usage), got.Completed)
	}
	return got
}

func TestHarnessLoopbackSSE(t *testing.T) {
	var token = unique()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": ready\r\n\r\nid: one\r\nevent: stream.event\r\ndata: {\"id\":\"one\",\r\ndata: \"type\":\"stream.event\",\"stream_event\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\r\n\r\n")
	}))
	defer local.Close()
	sub := subscribe(t, &daemon{lab: &lab{token: token}, url: local.URL, client: local.Client()})
	defer sub.close()
	event, err := sub.next()
	check(t, err)
	if event.Frame == nil || event.Frame.Text != "hello" {
		t.Fatalf("wrong SSE payload: %+v", event)
	}
}
func TestReferenceRoomRESTSSEAndResume(t *testing.T) {
	lab := newLab(t)
	reference := official(t, lab)
	server := lab.start(t)
	checkCatalog(t, catalog(t, server, false), reference, "reference-adapter")
	remote := api[models](t, server, "GET", "/agents/reference-adapter/models", nil, 200)
	direct := callOne[models](t, lab, reference, obj{"op": "list_models", "executable": callOne[probe](t, lab, reference, obj{"op": "probe", "env_hint_path": ""}, "probe_result").Executable}, "model_catalog")
	if !reflect.DeepEqual(remote, direct) {
		t.Fatalf("REST models differ from direct list_models: %+v / %+v", remote, direct)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	denied, err := server.raw(ctx, "GET", "/events", nil, false)
	check(t, err)
	denied.Body.Close()
	if denied.StatusCode != 401 && denied.StatusCode != 403 {
		t.Fatalf("unauthenticated SSE: HTTP %d", denied.StatusCode)
	}
	ch := addMember(t, server, newRoom(t, server), "reference-adapter")
	var previous message
	var session string
	for index := 0; index < 2; index++ {
		sub := subscribe(t, server)
		prompt := "echo-" + unique()
		user := submitText(t, server, ch, prompt)
		frames, terminal := sub.turn(t, ch, user.Seq)
		sub.close()
		wire := success(t, frames)
		saved := result(t, server, ch, user.Seq, "completed")
		check(t, referenceOutput(frames, prompt, lab.project))
		check(t, referenceOutput(saved.Trace, prompt, lab.project))
		if terminal.ID != saved.ID || terminal.Status != "completed" || saved.ID == previous.ID || saved.Body != wire.Text || !reflect.DeepEqual(success(t, saved.Trace), wire) {
			t.Fatal("live SSE and persisted reply differ")
		}
		state := memberState(t, server, ch, "idle")
		if state.Session != wire.Session || index == 1 && wire.Session != session {
			t.Fatal("session not preserved across turns")
		}
		if index == 0 {
			previous = saved
			session = wire.Session
			logical := api[struct {
				Room struct {
					Session string `json:"active_session_id"`
				}
			}](t, server, "GET", "/rooms/"+ch.id, nil, 200).Room.Session
			canvasPath := "/rooms/" + ch.id + "/sessions/" + logical + "/canvas"
			var before chatroom.Canvas
			eventually(t, "final public canvas", 5*time.Second, func() bool {
				plans := api[struct{ Plans []chatroom.ExecutionPlan }](t, server, "GET", "/rooms/"+ch.id+"/plans", nil, 200).Plans
				if len(plans) != 1 || plans[0].Status != chatroom.PlanStatusCompleted {
					return false
				}
				before = api[chatroom.Canvas](t, server, "GET", canvasPath, nil, 200)
				return before.Revisions[plans[0].ID] == plans[0].Revision && len(before.Nodes) == 1 && before.Nodes[0].Status == chatroom.NodeStatusCompleted
			})
			server.stop(t)
			// A durable SQL transition may precede the atomic file replacement.
			// Restore a stale projection to exercise that crash window in a fresh process.
			stale := chatroom.Canvas{SessionID: logical, Nodes: []chatroom.CanvasNode{}, Edges: []chatroom.CanvasEdge{}, Revisions: map[string]int64{}}
			data, err := json.Marshal(stale)
			check(t, err)
			file := filepath.Join(lab.project, "docs", ".suxuan", logical, "dag.json")
			check(t, os.WriteFile(file, data, 0600))
			server = lab.start(t)
			repaired := api[chatroom.Canvas](t, server, "GET", canvasPath, nil, 200)
			if !reflect.DeepEqual(before, repaired) {
				t.Fatalf("restart restored a different canvas: %+v", repaired)
			}
			disk, err := os.ReadFile(file)
			check(t, err)
			var graph chatroom.Canvas
			check(t, json.Unmarshal(disk, &graph))
			if !reflect.DeepEqual(before, graph) {
				t.Fatal("stale dag.json persisted after recovery")
			}

			reread := result(t, server, ch, user.Seq, "completed")
			if reread.ID != saved.ID || reread.Seq != saved.Seq || reread.Sender != saved.Sender || reread.Body != "" || !reread.BodyUnavailable || memberState(t, server, ch, "idle").Session != session {
				t.Fatal("restart lost the execution identity, native binding or live-only status")
			}
			for _, event := range reread.Trace {
				if event.Type == "text_delta" || event.Text != "" || event.Error != "" || len(event.Raw) > 0 {
					t.Fatal("restart reconstructed an agent output from persisted trace records")
				}
			}
		}
	}
}
