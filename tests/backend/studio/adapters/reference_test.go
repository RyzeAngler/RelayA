package adapters_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type spec struct {
	ID, Version, Protocol, Entrypoint string
	Display                           string `json:"display_name"`
	Capabilities                      map[string]bool
}

func readSpec(t *testing.T, path string) spec {
	t.Helper()
	var value spec
	check(t, json.Unmarshal(file(t, filepath.Join(path, manifestFile)), &value))
	return value
}
func official(t *testing.T, lab *lab) string {
	t.Helper()
	src := filepath.Join(repo(t), "plugins/adapters/suxuan-adapter-reference")
	dest := filepath.Join(lab.root, "reference-adapter")
	check(t, filepath.WalkDir(src, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, relative)
		if item.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return &os.PathError{Op: "install regular reference file", Path: path, Err: fs.ErrInvalid}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	}))
	value := readSpec(t, dest)
	if value.ID != referenceID || value.Protocol != protocol || value.Entrypoint != "bin/suxuan-adapter-reference" {
		t.Fatalf("invalid official reference manifest: %+v", value)
	}
	entry := filepath.Join(dest, value.Entrypoint)
	info, err := os.Stat(entry)
	check(t, err)
	line, _, _ := strings.Cut(string(file(t, entry)), "\n")
	if info.Mode().Perm()&0111 == 0 || !strings.HasPrefix(line, "#!") || !strings.Contains(line, "node") {
		t.Fatal("official entrypoint must be an executable Node shebang file")
	}
	return dest
}

type probe struct {
	Available           bool
	Executable, Version string
}
type models struct {
	Default string `json:"default_model"`
	Models  []struct{ ID string }
	Custom  bool     `json:"custom_allowed"`
	Fast    bool     `json:"supports_fast_mode"`
	Efforts []string `json:"reasoning_efforts"`
}

func directFrames(t *testing.T, lab *lab, path string, input obj) []json.RawMessage {
	t.Helper()
	entry := filepath.Join(path, readSpec(t, path).Entrypoint)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, entry)
	cmd.WaitDelay = 3 * time.Second
	cmd.Dir = lab.project
	cmd.Env = []string{"HOME=" + lab.base, "PATH=" + lab.tools, "TMPDIR=" + dir(t, filepath.Join(lab.base, "tmp"))}
	input["protocol"] = protocol
	cmd.Stdin = bytes.NewReader(append(encode(t, input), '\n'))
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("%s: %v: %s", input["op"], err, tail(exit.Stderr, 512))
		}
		t.Fatal(err)
	}
	if len(out) == 0 || out[len(out)-1] != '\n' {
		t.Fatal("missing complete NDJSON line")
	}
	lines := bufio.NewScanner(bytes.NewReader(out))
	lines.Buffer(make([]byte, 4096), 4<<20+2)
	var values []json.RawMessage
	for lines.Scan() {
		var frameType struct{ Type string }
		check(t, json.Unmarshal(lines.Bytes(), &frameType))
		if frameType.Type == "" {
			t.Fatal("response without type")
		}
		values = append(values, bytes.Clone(lines.Bytes()))
	}
	check(t, lines.Err())
	return values
}
func callOne[T any](t *testing.T, lab *lab, path string, input obj, kind string) T {
	t.Helper()
	values := directFrames(t, lab, path, input)
	if len(values) != 1 {
		t.Fatalf("%s: %d frames, want 1", input["op"], len(values))
	}
	var header struct{ Type string }
	check(t, json.Unmarshal(values[0], &header))
	if header.Type != kind {
		t.Fatalf("%s: got %s, want %s", input["op"], header.Type, kind)
	}
	var value T
	check(t, json.Unmarshal(values[0], &value))
	return value
}
func exerciseProtocol(t *testing.T, lab *lab, path string) {
	t.Helper()
	probeResult := callOne[probe](t, lab, path, obj{"op": "probe", "env_hint_path": ""}, "probe_result")
	if !probeResult.Available || !filepath.IsAbs(probeResult.Executable) {
		t.Fatalf("invalid probe result: %+v", probeResult)
	}
	info, err := os.Stat(probeResult.Executable)
	check(t, err)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		t.Fatal("probe did not return a usable executable")
	}
	sync := callOne[struct{ Status string }](t, lab, path, obj{"op": "prepare_project", "working_dir": lab.project}, "project_sync")
	if sync.Status != "cwd_only" && sync.Status != "registered" {
		t.Fatalf("project sync: %s", sync.Status)
	}
	catalog := callOne[models](t, lab, path, obj{"op": "list_models", "executable": probeResult.Executable}, "model_catalog")
	found := catalog.Default == ""
	for _, model := range catalog.Models {
		if model.ID == "" {
			t.Fatal("empty model ID")
		}
		found = found || model.ID == catalog.Default
	}
	if !found {
		t.Fatal("default model not in catalog")
	}
	session := ""
	for index := 0; index < 2; index++ {
		prompt := "echo-" + unique()
		values := directFrames(t, lab, path, obj{"op": "run_turn", "executable": probeResult.Executable, "request": obj{"submission_id": unique(), "room_agent_id": "offline-member", "working_dir": lab.project, "prompt": prompt, "provider_session_id": session, "model": catalog.Default, "reasoning_effort": "", "fast_mode": false, "no_file_edit_hint": true}})
		var frames []frame
		for _, value := range values {
			var event frame
			check(t, json.Unmarshal(value, &event))
			switch event.Type {
			case "session_started", "text_delta", "tool_step", "raw_usage", "completed":
			default:
				t.Fatalf("unexpected provider frame %s", event.Type)
			}
			frames = append(frames, event)
		}
		got := success(t, frames)
		if readSpec(t, path).ID == "reference-adapter" {
			check(t, referenceOutput(frames, prompt, lab.project))
		}
		if index == 1 && got.Session != session {
			t.Fatal("direct resume changed the session identity")
		}
		session = got.Session
	}
}
func TestOfficialReferenceProtocol(t *testing.T) {
	lab := newLab(t)
	exerciseProtocol(t, lab, official(t, lab))
}
func TestHarnessRealNodeProtocol(t *testing.T) {
	lab := newLab(t)
	exerciseProtocol(t, lab, install(t, lab.root, "contract-channel", "normal", "1.0.0"))
}
