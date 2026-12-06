package sessionfiles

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
	if err := store.EnsureMember(root, id, "codex"); err != nil {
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
	ref, err := store.InspectDelivery(root, id, output, "stage-markdown")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.ReadDelivery(root, id, ref); err != nil || got != exampleReport {
		t.Fatalf("%q, %v", got, err)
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

func TestReadCurrentDeliveryRejectsUnsafeFiles(t *testing.T) {
	store := Store{}
	root := t.TempDir()
	id := uuid.NewString()
	if err := store.EnsureMember(root, id, "author"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "docs", ".suxuan", id, "author")
	outside := filepath.Join(root, "outside.md")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
		create     func(string) error
	}{
		{"symlink", "link.md", func(target string) error { return os.Symlink(outside, target) }},
		{"hardlink", "same.md", func(target string) error { return os.Link(outside, target) }},
		{"invalid json", "bad.json", func(target string) error { return os.WriteFile(target, []byte("not JSON"), 0600) }},
		{"binary markdown", "binary.md", func(target string) error { return os.WriteFile(target, []byte("bad\x00content"), 0600) }},
		{"unsupported type", "script.sh", func(target string) error { return os.WriteFile(target, []byte("text"), 0600) }},
		{"over size", "large.md", func(target string) error {
			file, err := os.Create(target)
			if err != nil {
				return err
			}
			return errors.Join(file.Truncate(maxArtifactBytes+1), file.Close())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.create(filepath.Join(folder, tc.file)); err != nil {
				t.Fatal(err)
			}
			body, err := store.ReadCurrentDelivery(root, id, filepath.ToSlash(filepath.Join("docs", ".suxuan", id, "author", tc.file)), nil)
			if err == nil || body != "" {
				t.Fatalf("unexpected preview for %s", tc.name)
			}
		})
	}
}

func TestReportedDeliveryRequiresTheStoredFilename(t *testing.T) {
	store := Store{}
	root, id := t.TempDir(), uuid.NewString()
	const member = "author"
	if err := store.EnsureMember(root, id, member); err != nil {
		t.Fatal(err)
	}
	prefix := path.Join("docs", ".suxuan", id, member)
	actual := path.Join(prefix, "Report.json")
	otherSpelling := path.Join(prefix, "report.json")
	if err := os.WriteFile(filepath.Join(root, actual), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InspectReportedDelivery(root, id, otherSpelling, "json", nil); err == nil {
		t.Fatal("registered a filename that is not present in the directory")
	}
	if _, err := store.ReadCurrentDelivery(root, id, otherSpelling, nil); err == nil {
		t.Fatal("previewed a filename that is not present in the directory")
	}
	if _, err := store.InspectReportedDelivery(root, id, actual, "json", nil); err != nil {
		t.Fatalf("rejected the file's stored name: %v", err)
	}
}

func TestHistoricalPreviewUsesReceiptsAfterCaseOnlyRename(t *testing.T) {
	store := Store{}
	root, id := t.TempDir(), uuid.NewString()
	const member = "author"
	if err := store.EnsureMember(root, id, member); err != nil {
		t.Fatal(err)
	}
	prefix := path.Join("docs", ".suxuan", id, member)
	original := path.Join(prefix, "Report.json")
	current := path.Join(prefix, "report.json")
	oldFile, newFile := filepath.Join(root, original), filepath.Join(root, current)
	if err := os.WriteFile(oldFile, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	ref := refFor(original, []byte("{}"))
	// Use an intermediate name so the rename also changes the stored spelling
	// on case-insensitive filesystems.
	intermediate := filepath.Join(root, prefix, "intermediate.json")
	if err := os.Rename(oldFile, intermediate); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(intermediate, newFile); err != nil {
		t.Fatal(err)
	}
	published := []chatroom.DeliveryRef{ref}
	if got, err := store.ReadCurrentDelivery(root, id, current, published); err != nil || got != "{}" {
		t.Fatalf("expected verified bytes from the new spelling, got %q, %v", got, err)
	}
	if err := os.WriteFile(newFile, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadCurrentDelivery(root, id, current, published); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("changed bytes after a case-only rename: %v", err)
	}
	if _, err := store.InspectReportedDelivery(root, id, current, "json", []string{original}); err == nil {
		t.Fatal("registered the case-only rename of a preexisting file as new")
	}
	_, lookup := os.Stat(oldFile)
	if lookup == nil {
		return
	}
	if !errors.Is(lookup, os.ErrNotExist) {
		t.Fatal(lookup)
	}
	// On a case-sensitive volume a distinct file may use the old spelling.
	if err := os.WriteFile(oldFile, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ReadCurrentDelivery(root, id, current, published); err != nil || got != "[]" {
		t.Fatalf("a different file's receipt overrode the preview: %q, %v", got, err)
	}
	if _, err := store.InspectReportedDelivery(root, id, current, "json", []string{original}); err != nil {
		t.Fatalf("rejected a distinct file that uses a different case: %v", err)
	}
}
