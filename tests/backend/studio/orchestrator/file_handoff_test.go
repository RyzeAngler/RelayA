package orchestrator_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/planfiles"
)

type deliveredTurn struct {
	request  agentruntime.TurnRequest
	path     string
	document string
	value    string
}

// These two drivers use only the prompt and the working directory a real CLI
// receives. The consumer learns the generated business value by opening the
// exact file named in its prompt.
func fileHandoffDriver(kind agentruntime.AgentType, consumer bool, results chan<- deliveredTurn) *fakeDriver {
	return &fakeDriver{kind: kind, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		_, output, ok := strings.Cut(r.Prompt, "\n\n交付文件：\n- ")
		output = strings.TrimSpace(output)
		if !ok || strings.Contains(output, "\n") || !filepath.IsLocal(output) {
			return fmt.Errorf("expected one output file in prompt: %s", r.Prompt)
		}
		var value string
		title := "订单字段"
		if consumer {
			_, inputs, ok := strings.Cut(r.Prompt, "\n\n输入文件：\n- ")
			input, _, ends := strings.Cut(inputs, "\n\n")
			if !ok || !ends || !filepath.IsLocal(input) {
				return fmt.Errorf("expected an input file in prompt: %s", r.Prompt)
			}
			file, err := os.ReadFile(filepath.Join(r.WorkingDir, filepath.FromSlash(input)))
			if err != nil {
				return err
			}
			_, section, ok := strings.Cut(string(file), "\n\n## 交付内容\n\n")
			value, _, ends = strings.Cut(section, "\n\n")
			if !ok || !ends || value == "" || strings.Contains(r.Prompt, value) {
				return fmt.Errorf("business value must be handed off only in the input file")
			}
			title = "客户端字段对照"
		} else {
			value = "order_field_" + uuid.NewString()
		}
		document := fmt.Sprintf("# %s\n\n## 交付内容\n\n%s\n\n## 依据与验证\n\n已核对本轮字段。\n", title, value)
		if err := os.WriteFile(filepath.Join(r.WorkingDir, filepath.FromSlash(output)), []byte(document), 0600); err != nil {
			return err
		}
		results <- deliveredTurn{request: r, path: output, document: document, value: value}

		// Some CLIs echo the file body in a tool frame and in streamed chat.
		// Neither channel may turn the database into a second artifact store.
		raw, err := json.Marshal(map[string]string{"content": document})
		if err != nil {
			return err
		}
		return emitAll(emit,
			agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-" + string(kind)},
			agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "write_file", CapabilityKind: "tool", RawJSON: raw},
			agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: document},
			agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
}

func TestSessionFileHandoffAcrossMembersAndNativeTurns(t *testing.T) {
	results := make(chan deliveredTurn, 4)
	a := fileHandoffDriver(agentruntime.Codex, false, results)
	b := fileHandoffDriver(agentruntime.Claude, true, results)
	f := prepare(t, a, b)
	scheduler := application.NewPlanScheduler(f.plans, f.o, planfiles.Store{})
	registry := fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{a.kind: a, b.kind: b}}
	service := application.NewPlanService(f.plans, f.rooms, f.projects, f.messages, registry, f.events, scheduler)

	session := f.room.ActiveSessionID
	id, err := uuid.Parse(session)
	if err != nil || id.String() != session {
		t.Fatalf("new session %q is not a canonical UUID", session)
	}
	base := path.Join("docs/.suxuan", session)
	var values []string
	for round := 1; round <= 2; round++ {
		source := fmt.Sprintf("@{%s:%s} 写第%d版订单字段文档，再交给 @{%s:%s} 写第%d版客户端字段对照",
			f.agents[0].ID, f.agents[0].DisplayName, round, f.agents[1].ID, f.agents[1].DisplayName, round)
		plan, err := service.Draft(t.Context(), f.room.ID, application.DraftPlanRequest{
			RoomID: f.room.ID, SessionID: session, EncodedText: source, ClientSubmissionID: uuid.NewString(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if plan.Status == chatroom.PlanStatusDraft {
			if _, err = scheduler.Confirm(t.Context(), f.room.ID, plan.ID); err != nil {
				t.Fatal(err)
			}
		}
		plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusCompleted)
		if len(plan.Nodes) != 2 || !slices.Equal(plan.Nodes[1].InputFiles, []string{plan.Nodes[0].OutputFile}) {
			t.Fatalf("expected one file dependency: %+v", plan.Nodes)
		}
		if path.Dir(plan.Nodes[0].OutputFile) == path.Dir(plan.Nodes[1].OutputFile) {
			t.Fatal("agents share an artifact directory")
		}
		canvas, err := scheduler.ReadSessionCanvas(t.Context(), f.room.ID, session)
		if err != nil {
			t.Fatal(err)
		}
		wantEdge := chatroom.CanvasEdge{From: plan.ID + "/" + plan.Nodes[0].ID, To: plan.ID + "/" + plan.Nodes[1].ID, Path: plan.Nodes[0].OutputFile}
		if len(canvas.Edges) != round || !slices.Contains(canvas.Edges, wantEdge) || canvas.Revisions[plan.ID] != plan.Revision {
			t.Fatalf("canvas delivery evidence: got %+v, want %+v", canvas, wantEdge)
		}
		var producedValue string
		for i, node := range plan.Nodes {
			select {
			case turn := <-results:
				member := f.agents[i]
				if turn.request.RoomAgentID != member.ID || turn.path != node.OutputFile || path.Dir(turn.path) != path.Join(base, member.ArtifactDir) || member.ArtifactDir == "" {
					t.Fatalf("wrong member or published path: member=%+v, path=%q, node=%+v", member, turn.path, node)
				}
				if i == 0 {
					producedValue = turn.value
					values = append(values, turn.value)
				} else if turn.value != producedValue {
					t.Fatalf("consumer used %q, producer supplied %q", turn.value, producedValue)
				}
				prompt := turn.request.Prompt
				t.Logf("MEMBER_PROMPT round=%d member=%s\n%s\nEND_MEMBER_PROMPT", round, member.ArtifactDir, prompt)
				t.Logf("DELIVERY_FILE %s\n%sEND_DELIVERY_FILE", turn.path, turn.document)
				for _, internal := range []string{f.room.ID, f.project.ID, member.ID, plan.ID, plan.SourceMsgID, plan.ClientSubmissionID, "session_id", "node_id", "plan_seq", "verdict:", "YAML"} {
					if strings.Contains(prompt, internal) {
						t.Fatalf("internal detail %q in prompt: %s", internal, prompt)
					}
				}
				card := node.Task
				if len(node.InputFiles) > 0 {
					card += "\n\n输入文件：\n- " + strings.Join(node.InputFiles, "\n- ")
				}
				card += "\n\n交付文件：\n- " + node.OutputFile
				if round == 1 {
					for _, required := range []string{path.Dir(node.OutputFile), path.Join(base, "memory.jsonl"), strings.TrimSpace(chatroom.StageDeliveryTemplate), card} {
						if !strings.Contains(prompt, required) {
							t.Fatalf("missing %q from initial prompt: %s", required, prompt)
						}
					}
					if turn.request.ProviderSessionID != "" {
						t.Fatal("new native session had a preexisting binding")
					}
				} else if prompt != card || turn.request.ProviderSessionID != "native-"+string(member.AgentType) {
					t.Fatalf("unexpected continuation: prompt=%q native=%q", prompt, turn.request.ProviderSessionID)
				}
				restored, err := service.Artifact(t.Context(), f.room.ID, plan.ID, node.ID)
				if err != nil || restored != turn.document {
					t.Fatalf("artifact readback changed: %q err=%v", restored, err)
				}
				want := chatroom.DeliveryRef{Path: turn.path, Bytes: int64(len(restored)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(restored)))}
				if !slices.Equal(node.Deliveries, []chatroom.DeliveryRef{want}) {
					t.Fatalf("persisted references = %+v, want %+v", node.Deliveries, want)
				}
			default:
				t.Fatalf("execution completed without member %d writing its file", i)
			}
		}
	}
	for _, name := range []string{"dag.json", "memory.jsonl"} {
		content, err := os.ReadFile(filepath.Join(f.root, base, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("SESSION_FILE %s\n%sEND_SESSION_FILE", name, content)
	}
	for _, filename := range []string{f.dbPath, f.dbPath + "-wal"} {
		contents, err := os.ReadFile(filename)
		if err != nil || len(contents) == 0 {
			t.Fatalf("inspect live SQLite storage %s: %v", filename, err)
		}
		for _, value := range values {
			if bytes.Contains(contents, []byte(value)) {
				t.Fatalf("artifact content persisted in %s", filepath.Base(filename))
			}
		}
	}
}

func TestRepairDeliveryWithoutRepeatingNativeTurn(t *testing.T) {
	var runs atomic.Int32
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		runs.Add(1)
		_, name, ok := strings.Cut(r.Prompt, "\n\n交付文件：\n- ")
		if !ok {
			return fmt.Errorf("missing delivery path")
		}
		if err := os.WriteFile(filepath.Join(r.WorkingDir, name), []byte("# 尚缺依据\n"), 0600); err != nil {
			return err
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	scheduler := application.NewPlanScheduler(f.plans, f.o, planfiles.Store{})
	service := application.NewPlanService(f.plans, f.rooms, f.projects, f.messages, fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{driver.kind: driver}}, f.events, scheduler)
	plan, err := service.Draft(t.Context(), f.room.ID, application.DraftPlanRequest{RoomID: f.room.ID, SessionID: f.room.ActiveSessionID, ClientSubmissionID: "repair", EncodedText: "核对字段", DeliveryMode: "files", Outputs: []chatroom.DeliverySpec{{Path: "字段说明.md", Format: "stage-markdown"}}})
	if err != nil {
		t.Fatal(err)
	}
	plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusPaused)
	node := plan.Nodes[0]
	if !node.NativeCompleted || len(node.Deliveries) != 0 || !strings.Contains(node.ErrorText, "行") {
		t.Fatalf("missing native or file validation state: %+v", node)
	}
	body := "# 字段说明\n\n## 交付内容\n\n字段与说明一致。\n\n## 依据与验证\n\n已与响应样例逐项核对。\n"
	if err = os.WriteFile(filepath.Join(f.root, node.OutputFile), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = scheduler.Recheck(t.Context(), f.room.ID, plan.ID, node.ID, nil); err != nil {
		t.Fatal(err)
	}
	plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusCompleted)
	if runs.Load() != 1 || len(plan.Nodes[0].Deliveries) != 1 {
		t.Fatalf("recheck reran native work or lost delivery: %+v", plan.Nodes[0])
	}
}

func TestFinalReplySelectsNamedFileFromDirectSubmission(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		_, tail, ok := strings.Cut(r.Prompt, "本次会话你的交付目录是 ")
		if !ok {
			return fmt.Errorf("missing directory in initial prompt")
		}
		dir, _, ok := strings.Cut(tail, "/，")
		if !ok {
			return fmt.Errorf("missing directory separator")
		}
		name := path.Join(dir, "字段 样例.json")
		draft := path.Join(dir, "中间稿.md")
		for n, content := range map[string]string{name: "{\"code\":200}", draft: "草稿"} {
			if err := os.WriteFile(filepath.Join(r.WorkingDir, n), []byte(content), 0600); err != nil {
				return err
			}
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "草稿路径\n" + draft}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed, FinalText: "[字段样例](" + strings.ReplaceAll(name, " ", "%20") + ")"})
	}}
	f := prepare(t, driver)
	application.NewPlanScheduler(f.plans, f.o, planfiles.Store{})
	input := application.PostMessageRequest{ContentMarkdown: "提供字段样例", ClientSubmissionID: "example", MentionAll: true}
	message, err := f.o.PostMessage(t.Context(), f.room.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.o.PostMessage(t.Context(), f.room.ID, input)
	if err != nil || again.ID != message.ID {
		t.Fatalf("duplicate submission: %v", err)
	}
	plan, err := f.plans.PlanBySubmission(t.Context(), f.room.ID, f.room.ActiveSessionID, "example")
	if err != nil {
		t.Fatal(err)
	}
	plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusCompleted)
	if d := plan.Nodes[0].Deliveries; len(d) != 1 || path.Base(d[0].Path) != "字段 样例.json" {
		t.Fatalf("unexpected deliveries %+v", d)
	}
}
