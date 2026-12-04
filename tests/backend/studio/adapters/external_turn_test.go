package adapters_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

const channelID = "contract-channel"

func settings(t *testing.T, path, mode, version string) {
	t.Helper()
	put(t, filepath.Join(path, "settings.json"), encode(t, obj{"mode": mode, "version": version}), 0600)
}
func mark(t *testing.T, path, name string) {
	t.Helper()
	put(t, filepath.Join(path, name), []byte("ready\n"), 0600)
}
func markerPID(t *testing.T, path, name string) int {
	t.Helper()
	var pid int
	ready := filepath.Join(path, name)
	eventually(t, name, 15*time.Second, func() bool {
		data, err := os.ReadFile(ready)
		if os.IsNotExist(err) {
			return false
		}
		check(t, err)
		check(t, json.Unmarshal(data, &pid))
		if pid <= 1 {
			t.Fatal("invalid fixture PID")
		}
		return true
	})
	return pid
}

type observation struct {
	Present              []string
	Control, Resume, Cwd string
}

func observed(t *testing.T, path, op string) observation {
	t.Helper()
	var value observation
	check(t, json.Unmarshal(file(t, filepath.Join(path, "observed-"+op+".json")), &value))
	return value
}
func TestExternalOperationEnvironment(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "normal", "1.0.0")
	server := lab.start(t)
	checkCatalog(t, catalog(t, server, true), path, channelID)
	_ = api[models](t, server, "GET", "/agents/"+channelID+"/models", nil, 200)
	ch := addMember(t, server, newRoom(t, server), channelID)
	user := submit(t, server, ch)
	result(t, server, ch, user.Seq, "completed")
	for _, op := range []string{"probe", "list_models", "prepare_project", "run_turn"} {
		t.Run(op, func(t *testing.T) {
			value := observed(t, path, op)
			if len(value.Present) != 0 || value.Control != "present" {
				t.Fatalf("management key names present=%v, ordinary marker present=%t", value.Present, value.Control == "present")
			}
			if (op == "prepare_project" || op == "run_turn") && !sameDir(t, value.Cwd, lab.project) {
				t.Fatal("wrong working_dir")
			}
		})
	}
}
func sameDir(t *testing.T, left, right string) bool {
	t.Helper()
	first, err := os.Stat(left)
	check(t, err)
	second, err := os.Stat(right)
	check(t, err)
	return os.SameFile(first, second)
}
func TestExternalModelOptionsUseAdapterCatalog(t *testing.T) {
	lab := newLab(t)
	install(t, lab.root, channelID, "model-options", "1.0.0")
	server := lab.start(t)
	ch := newRoom(t, server)
	invalidMember := obj{"agent_type": channelID, "display_name": "External", "model_name": "unknown-model"}
	rejectModel := func(method, path string, input obj) {
		t.Helper()
		resp, err := server.raw(t.Context(), method, path, encode(t, input), true)
		check(t, err)
		defer resp.Body.Close()
		var reply struct{ Message string }
		check(t, json.NewDecoder(resp.Body).Decode(&reply))
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(reply.Message, "unsupported model") {
			t.Fatalf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, reply.Message)
		}
	}
	roomPath := "/projects/" + ch.project + "/rooms"
	rejectModel("POST", roomPath, obj{"agents": []obj{invalidMember}})
	rooms := api[struct{ Rooms []chatroom.Room }](t, server, "GET", roomPath, nil, 200).Rooms
	if len(rooms) != 1 || rooms[0].ID != ch.id {
		t.Fatalf("rejected model created a room: %+v", rooms)
	}
	membersPath := "/rooms/" + ch.id + "/agents"
	rejectModel("POST", membersPath, invalidMember)
	members := func() []chatroom.RoomAgent {
		return api[struct{ Agents []chatroom.RoomAgent }](t, server, "GET", membersPath, nil, 200).Agents
	}
	if got := members(); len(got) != 0 {
		t.Fatalf("rejected model added members: %+v", got)
	}
	ch = addMember(t, server, ch, channelID)
	path := "/room-agents/" + ch.member
	api[chatroom.RoomAgent](t, server, "PATCH", path, obj{"model_name": "offline"}, 200)
	rejectModel("PATCH", path, obj{"model_name": "unknown-model"})
	if got := members(); len(got) != 1 || got[0].ID != ch.member || got[0].ModelName != "offline" || got[0].FastMode || got[0].ReasoningEffort != "" {
		t.Fatalf("rejected model changed member settings: %+v", got)
	}
	selected := api[map[string]any](t, server, "PATCH", path, obj{"fast_mode": true, "reasoning_effort": "careful"}, 200)
	if selected["fast_mode"] != true || selected["reasoning_effort"] != "careful" {
		t.Fatalf("advertised model options not persisted: %v", selected)
	}
	for _, invalid := range []obj{{"model_name": "basic"}, {"reasoning_effort": "balanced"}, {"model_name": "unknown-model"}} {
		resp, err := server.raw(t.Context(), "PATCH", path, encode(t, invalid), true)
		check(t, err)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid options %v: HTTP %d", invalid, resp.StatusCode)
		}
	}
}

func TestRolloverUsesExternalAdaptersAdvertisedCapabilities(t *testing.T) {
	lab := newLab(t)
	install(t, lab.root, channelID, "normal", "1.0.0")
	server := lab.start(t)
	ch := addMember(t, server, newRoom(t, server), channelID)
	first := submit(t, server, ch)
	result(t, server, ch, first.Seq, "completed")
	previous := memberState(t, server, ch, "idle").Session
	rollover := api[application.SessionRolloverResult](t, server, "POST", "/room-agents/"+ch.member+"/new-session", nil, 200)
	if previous == "" || rollover.Checkpoint.PreviousSessionID != previous || !strings.Contains(rollover.Checkpoint.SummaryMarkdown, "resume="+previous) || rollover.Agent.ProviderSessionID != "" {
		t.Fatalf("external summary did not rotate the bound session: %+v", rollover)
	}
}

func TestTerminalOnlyAdapterRoutesIndependentlyOfChat(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "terminal-only", "1.0.0")
	spec := manifest(channelID, "1.0.0")
	spec["capabilities"].(obj)["native_tui"] = true
	put(t, filepath.Join(path, manifestFile), encode(t, spec), 0600)
	registry, err := drivers.NewDiscoveredRegistry(t.Context(), drivers.CommandConfig{Environment: lab.env(t, nil), UserAdapterDir: lab.root})
	check(t, err)
	defer registry.Shutdown(context.Background())
	if _, err := registry.Lookup(channelID); err == nil {
		t.Fatal("terminal-only adapter admitted a chat turn")
	}
	target := application.TerminalTarget{Agent: chatroom.RoomAgent{AgentType: channelID, ProviderSessionID: "reference-session"}, Project: chatroom.Project{RootPath: lab.project}}
	command, err := registry.ResolveTerminal(t.Context(), target)
	check(t, err)
	if !filepath.IsAbs(command.Executable) || !slices.Equal(command.Args, []string{"--version"}) || command.Directory != lab.project || !slices.Contains(command.Environment, "TERM=screen") {
		t.Fatalf("incorrect terminal command: %+v", command)
	}
	for _, item := range command.Environment {
		if item == "PATH=/not-a-trusted-path" || strings.HasPrefix(item, "DYLD_") || strings.HasPrefix(item, "SUXUAN_API_TOKEN=") {
			t.Fatalf("unsafe terminal environment entry: %s", item)
		}
	}
}
func TestRefreshPinsInFlightAdapter(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "gate", "1.0.0")
	server := lab.start(t)
	t.Cleanup(func() { mark(t, path, "teardown") })
	ch := addMember(t, server, newRoom(t, server), channelID)
	first := submit(t, server, ch)
	markerPID(t, path, "turn.ready")
	entryPath := filepath.Join(path, "entry.cjs")
	put(t, entryPath, append(file(t, entryPath), '\n'), 0700)
	settings(t, path, "normal", "2.0.0")
	rewrite(t, path, func(value obj) { value["version"] = "2.0.0" })
	inv := catalog(t, server, true)
	checkCatalog(t, inv, path, channelID)
	if field[string](t, entry(t, inv, channelID), "plugin_version") != "2.0.0" {
		t.Fatal("refresh did not publish new version")
	}
	memberState(t, server, ch, "running")
	mark(t, path, "release")
	old := result(t, server, ch, first.Seq, "completed")
	before := memberState(t, server, ch, "idle")
	if old.Body != "generation=1.0.0;resume=fresh" || before.Session == "" {
		t.Fatal("in-flight turn did not finish with original generation")
	}
	second := submit(t, server, ch)
	next := result(t, server, ch, second.Seq, "completed")
	if next.Body != "generation=2.0.0;resume="+before.Session || observed(t, path, "run_turn").Resume != before.Session || memberState(t, server, ch, "idle").Session != before.Session {
		t.Fatal("new generation did not receive the persisted input session")
	}
}
func TestExternalTurnTerminalContract(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "normal", "1.0.0")
	server := lab.start(t)
	base := newRoom(t, server)
	for _, mode := range []string{"context", "no-completed", "no-session", "different-session", "explicit-failed", "explicit-cancelled", "bad-frame", "nonzero"} {
		t.Run(mode, func(t *testing.T) {
			settings(t, path, "normal", "1.0.0")
			ch := addMember(t, server, newRoomInProject(t, server, base.project), channelID)
			if mode == "different-session" {
				user := submit(t, server, ch)
				result(t, server, ch, user.Seq, "completed")
			}
			before := memberState(t, server, ch, "idle")
			settings(t, path, mode, "1.0.0")
			sub := subscribe(t, server)
			defer sub.close()
			user := submit(t, server, ch)
			live, terminal := sub.turn(t, ch, user.Seq)
			want, status := "failed", "error"
			if mode == "explicit-cancelled" {
				want, status = "cancelled", "idle"
			}
			saved := result(t, server, ch, user.Seq, want)
			state := memberState(t, server, ch, status)
			if terminal.ID != saved.ID || terminal.Status != want {
				t.Fatal("SSE/REST disagree on failed turn")
			}
			if want == "failed" && state.Error == "" && lastError(saved.Trace) == "" {
				t.Fatal("failed silently")
			}
			if mode == "different-session" && (before.Session == "" || state.Session != before.Session) {
				t.Fatal("failed turn changed bound session")
			}
			if mode == "context" {
				for _, list := range [][]frame{live, saved.Trace} {
					for _, event := range list {
						if event.Type == "context_synced" && event.Name == "fixture-only-receipt" {
							t.Fatal("provider receipt leaked into stream or storage")
						}
					}
				}
				if state.Cursor != before.Cursor {
					t.Fatal("invalid provider receipt advanced sync cursor")
				}
			}
		})
	}
}
func newRoomInProject(t *testing.T, server *daemon, project string) room {
	t.Helper()
	data := api[struct{ ID string }](t, server, "POST", "/projects/"+project+"/rooms", obj{"title": "Isolated turn"}, 201)
	if data.ID == "" {
		t.Fatal("missing room ID")
	}
	return room{project: project, id: data.ID}
}
func TestFailedPreparationDoesNotAddMember(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "bad-prepare", "1.0.0")
	server := lab.start(t)
	ch := newRoom(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := server.raw(ctx, "POST", "/rooms/"+ch.id+"/agents", encode(t, obj{"agent_type": channelID, "display_name": "Offline member"}), true)
	check(t, err)
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusBadRequest {
		t.Fatalf("failed prepare gave HTTP %d", resp.StatusCode)
	}
	if observed(t, path, "prepare_project").Cwd == "" {
		t.Fatal("rejected before calling prepare_project")
	}
	agents := api[struct{ Agents []agent }](t, server, "GET", "/rooms/"+ch.id+"/agents", nil, 200)
	if len(agents.Agents) != 0 {
		t.Fatal("failed prepare left a room member")
	}
}
func TestExternalStreamLimits(t *testing.T) {
	lab := newLab(t)
	path := install(t, lab.root, channelID, "normal", "1.0.0")
	server := lab.start(t)
	base := newRoom(t, server)
	for _, test := range []struct {
		mode, status string
		length       int
	}{{"size-under", "completed", (4 << 20) - 1}, {"size-exact", "completed", 4 << 20}, {"size-over", "failed", (4 << 20) + 1}, {"stderr", "failed", 0}, {"normal", "completed", 0}} {
		t.Run(test.mode, func(t *testing.T) {
			settings(t, path, test.mode, "1.0.0")
			ch := addMember(t, server, newRoomInProject(t, server, base.project), channelID)
			user := submit(t, server, ch)
			msg := result(t, server, ch, user.Seq, test.status)
			if test.status == "completed" && test.length != 0 {
				const overhead = len(`{"type":"text_delta","text":""}`)
				if len(msg.Body) != test.length-overhead || strings.Trim(msg.Body, "d") != "" {
					t.Fatalf("truncated text payload: %d bytes", len(msg.Body))
				}
			}
			if test.status == "failed" {
				diagnostic := memberState(t, server, ch, "error").Error
				if diagnostic == "" {
					t.Fatal("missing limit diagnostic")
				}
				if test.mode == "stderr" {
					if strings.Contains(diagnostic, "RETAIN-TAIL") {
						t.Fatal("native stderr leaked into persistent member state")
					}
					// The complete bounded diagnostic is visible for the live turn. Member
					// metadata keeps only its error category for restart.
					diagnostic = ""
					for _, frame := range msg.Trace {
						if frame.Error != "" {
							diagnostic = frame.Error
						}
					}
					if !strings.Contains(diagnostic, "RETAIN-TAIL") || strings.Contains(diagnostic, "DISCARD-PREFIX") || len(diagnostic) > (16<<10)+1024 {
						t.Fatalf("bounded stderr: diagnostic %d bytes, prefix present=%t, tail marker count=%d; want one 16 KiB tail plus error context", len(diagnostic), strings.Contains(diagnostic, "DISCARD-PREFIX"), strings.Count(diagnostic, "RETAIN-TAIL"))
					}
				}
			}
			if test.mode == "normal" && msg.Body != fmt.Sprintf("generation=%s;resume=fresh", "1.0.0") {
				t.Fatal("healthy turn did not recover")
			}
		})
	}
}
