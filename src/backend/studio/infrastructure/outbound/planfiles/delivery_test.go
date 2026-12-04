package planfiles

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const exampleReport = "# 接口审阅\n\n## 交付内容\n\n保留旧字段。\n\n## 依据与验证\n\n对比了接口文件。\n"

func TestStageFormat(t *testing.T) {
	for name, data := range map[string]string{
		"minimal": exampleReport, "BOM and CRLF": "\ufeff" + strings.ReplaceAll(exampleReport, "\n", "\r\n"),
		"open issues": exampleReport + "\n## 待处理事项\n\n确认移除日期。\n",
		"code":        strings.Replace(exampleReport, "保留旧字段。", "```go\n## 假标题\n```", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateStage([]byte(data)); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, data := range map[string]string{
		"second missing": "# 标题\n\n## 交付内容\n\n文本\n",
		"empty section":  strings.Replace(exampleReport, "保留旧字段。", "", 1),
		"wrong order":    strings.Replace(exampleReport, "## 交付内容", "## 依据与验证", 1),
		"duplicate":      exampleReport + "\n## 依据与验证\n\n文本\n",
		"fenced fake":    strings.Replace(exampleReport, "## 依据与验证", "```\n## 依据与验证\n```", 1),
		"frontmatter":    "---\nagent: foo\n---\n" + exampleReport,
		"placeholder":    chatroom.StageDeliveryTemplate,
		"missing blank":  strings.Replace(exampleReport, "交付内容\n\n", "交付内容\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateStage([]byte(data)); err == nil || !strings.Contains(err.Error(), "行") {
				t.Fatalf("需要行号的诊断，得到 %v", err)
			}
		})
	}
}

func TestFileSessionPublishesAgentFileAndChecksDigest(t *testing.T) {
	store := Store{}
	root, id := t.TempDir(), uuid.NewString()
	output := path.Join("docs", ".suxuan", id, "codex", "审阅 意见.md")
	p := chatroom.ExecutionPlan{SessionID: id, ID: "run", Revision: 1, Nodes: []chatroom.PlanNode{{ID: "first", AgentID: "writer", Title: "写意见", OutputFile: output, Status: chatroom.NodeStatusPending}}}
	if err := store.EnsureSnapshot(root, p); err != nil {
		t.Fatal(err)
	}
	if err := store.RequireNewOutput(root, id, output); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root, output)
	if err := os.WriteFile(name, []byte(exampleReport), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.RequireNewOutput(root, id, output); err == nil {
		t.Fatal("accepted preexisting file")
	}
	if _, err := store.Capture(root, p, p.Nodes[0], "process chatter, never an artifact"); err != nil {
		t.Fatal(err)
	}
	ref, err := store.InspectDelivery(root, id, output, "stage-markdown")
	if err != nil {
		t.Fatal(err)
	}
	p.Revision = 2
	p.Nodes[0].Deliveries = []chatroom.DeliveryRef{ref}
	p.Nodes[0].Status = chatroom.NodeStatusCompleted
	p.Nodes = append(p.Nodes, chatroom.PlanNode{ID: "read", MessageID: "m", AgentID: "reader", Status: chatroom.NodeStatusCompleted, InputFiles: []string{output}})
	p.Nodes = append(p.Nodes, chatroom.PlanNode{ID: "not-received", MessageID: "preflight-error", AgentID: "reader", Status: chatroom.NodeStatusFailed, InputFiles: []string{output}})
	if got, err := store.ReadPlanArtifact(root, p, "first"); err != nil || got != exampleReport {
		t.Fatalf("%q, %v", got, err)
	}
	if err := store.SyncGraph(root, []chatroom.ExecutionPlan{p}); err != nil {
		t.Fatal(err)
	}
	g, err := store.ReadCanvas(root, id)
	if err != nil || len(g.Edges) != 1 || g.Edges[0].Path != output || g.Edges[0].From != "run/first" || g.Edges[0].To != "run/read" {
		t.Fatalf("edges %+v err=%v", g.Edges, err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "docs", ".suxuan", id, "dag.json"))
	if err != nil || strings.Contains(string(raw), "保留旧字段") {
		t.Fatalf("canvas leaked body: %v", err)
	}
	if err := os.Chmod(name, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(exampleReport+"修改"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyDelivery(root, id, ref); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("did not detect drift: %v", err)
	}
}

func TestFileSessionRespectsContractAndBoundaries(t *testing.T) {
	store := Store{}
	root, id := t.TempDir(), uuid.NewString()
	prefix := path.Join("docs", ".suxuan", id, "codex")
	if err := store.EnsureMember(root, id, "codex"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, format, body string
		ok                 bool
	}{
		{"source.md", "raw", "# Unmodified", true},
		{"bad.md", "stage-markdown", "# Unmodified", false},
		{"data.json", "json", "{}", true},
		{"broken.json", "json", "{", false},
	} {
		name := path.Join(prefix, tc.name)
		if err := os.WriteFile(filepath.Join(root, name), []byte(tc.body), 0644); err != nil {
			t.Fatal(err)
		}
		_, err := store.InspectDelivery(root, id, name, tc.format)
		if (err == nil) != tc.ok {
			t.Fatalf("%s: %v", name, err)
		}
	}
	out := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(out, []byte(exampleReport), 0644); err != nil {
		t.Fatal(err)
	}
	for _, link := range []struct {
		name string
		fn   func(string, string) error
	}{{"symlink", os.Symlink}, {"hardlink", os.Link}} {
		p := path.Join(prefix, link.name+".md")
		if err := link.fn(out, filepath.Join(root, p)); err != nil {
			t.Skipf("cannot make %s: %v", link.name, err)
		}
		if _, err := store.InspectDelivery(root, id, p, "raw"); err == nil {
			t.Fatal(link.name + " escaped ownership")
		}
	}
}

func TestSessionLockExclusive(t *testing.T) {
	root, id := t.TempDir(), uuid.NewString()
	s := Store{}
	release, err := s.LockSession(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := s.LockSession(root, id); !errors.Is(err, chatroom.ErrConflict) {
		if second != nil {
			_ = second()
		}
		t.Fatalf("second holder: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	release, err = s.LockSession(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryFileAndDispatchLockAreIndependent(t *testing.T) {
	store := Store{}
	root := t.TempDir()
	id := "81d82038-7b08-4d0d-af93-2049070f6279"
	release, err := store.LockDispatch(root, id)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := store.LockDispatch(root, id); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("second dispatcher acquired the same session: %v", err)
	}
	unlockMemory, err := store.LockSession(root, id)
	if err != nil {
		t.Fatalf("memory unavailable during execution: %v", err)
	}
	defer unlockMemory()
	dir, err := OpenSessionDirectory(root, id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	f, err := OpenMemoryFile(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := dir.Link("memory.jsonl", "alias"); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	for _, create := range []bool{false, true} {
		if f, err := OpenMemoryFile(dir, create); err == nil {
			f.Close()
			t.Fatalf("opened journal with a second link; create=%v", create)
		}
	}
}
