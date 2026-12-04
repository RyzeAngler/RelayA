//go:build unix

package drivers_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// This is a protocol fixture, not a native DeepSeek credential/model test.
func init() {
	if os.Getenv("SUXUAN_DSH_FIXTURE") != "1" {
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("dsh 0.2.2-rc.5")
		os.Exit(0)
	}
	if err := runDeepseekFixture(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type deepseekFixture struct {
	encoder         *json.Encoder
	waitID          int
	activeSession   string
	mode            string
	home            string
	trace           *os.File
	lock            *os.File
	child           *exec.Cmd
	childWait       chan error
	childSignal     chan os.Signal
	childSignalDone chan struct{}
}

func runDeepseekFixture() (result error) {
	if os.Getenv("SUXUAN_API_TOKEN") != "" || os.Getenv("SUXUAN_STUDIO_API_TOKEN") != "" {
		return errors.New("management token leaked to DeepSeek SDK")
	}
	if strings.Join(os.Args[1:], " ") == "--profile sdk --dump-config" {
		fmt.Println("- id: agent-default-model\n  name: '@deepseek-ai/dsh-agent-default-model'\n  config: {provider: native-fixture-provider, model: native-fixture-model}")
		os.Exit(0)
	}
	if strings.Join(os.Args[1:], " ") != "--profile sdk" {
		return errors.New("expected SDK profile with zero extra options")
	}
	trace, err := os.OpenFile(os.Getenv("SUXUAN_DSH_TRACE"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f := &deepseekFixture{encoder: json.NewEncoder(os.Stdout), mode: os.Getenv("SUXUAN_DSH_FIXTURE_MODE"), home: os.Getenv("DSH_HOME"), trace: trace}
	defer func() { result = errors.Join(result, f.close()) }()
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		if _, err := trace.Write(append(line, '\n')); err != nil {
			return err
		}
		var frame struct {
			ID     int
			Method string
			Result struct{ Outcome string }
			Params struct {
				SessionID        string `json:"sessionId"`
				ApprovalRequests bool
				Capabilities     struct{ UserQuestions bool }
			}
		}
		if err := json.Unmarshal(line, &frame); err != nil {
			return err
		}
		if f.mode == "approval" && frame.Method == "initialize" && (!frame.Params.ApprovalRequests || !frame.Params.Capabilities.UserQuestions) {
			return errors.New("SDK capabilities not negotiated")
		}
		if f.mode == "approval" && frame.Method == "" {
			if f.waitID == 0 || frame.ID != 701 || frame.Result.Outcome != "rejected" {
				return errors.New("expected a human denial while session/wait was in flight")
			}
			if err := f.event(f.activeSession, "turn/end", map[string]any{"turn": 1, "reason": map[string]string{"kind": "blocked"}}); err != nil {
				return err
			}
			if err := f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": f.waitID, "result": map[string]any{}}); err != nil {
				return err
			}
			continue
		}
		done, err := f.respond(frame.ID, frame.Method, frame.Params.SessionID)
		if err != nil || done {
			return err
		}
	}
	if f.mode == "cancel" {
		return nil
	}
	return scanner.Err()
}

func (f *deepseekFixture) respond(id int, method, sessionID string) (bool, error) {
	result := any(map[string]any{})
	switch method {
	case "initialize":
		if f.mode == "early_exit" {
			return true, nil
		}
		if f.mode == "malformed" {
			_, err := fmt.Fprintln(os.Stdout, "not JSON")
			return false, err
		}
		if f.mode == "wrong_id" {
			id += 100
		}
		result = map[string]any{"serverInfo": map[string]string{"name": "deepseek-harness-sdk-runtime", "version": "0.0.1"}}
	case "session/resume":
		if f.mode == "resume_error" {
			return false, f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32001, "message": "SessionAlreadyOwnedError"}})
		}
		if _, err := os.Stat(filepath.Join(f.home, "sessions", sessionID, "session.json")); err != nil {
			return false, err
		}
		if err := f.acquire(sessionID); err != nil {
			return false, err
		}
	case "session/prompt":
		if f.lock == nil {
			if err := f.acquire(sessionID); err != nil {
				return false, err
			}
		}
		if err := os.WriteFile(filepath.Join(f.home, "sessions", sessionID, "session.json"), []byte(`{}`), 0o600); err != nil {
			return false, err
		}
		if err := f.events(sessionID); err != nil {
			return false, err
		}
		result = map[string]string{"messageId": "user-message"}
		if f.mode == "foreign-claim" {
			result = map[string]string{"messageId": "different-input"}
		}
	case "session/wait":
		if f.mode == "approval" {
			f.waitID, f.activeSession = id, sessionID
			return false, f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": 701, "method": "approval/request", "params": map[string]string{"sessionId": sessionID, "toolName": "write", "reason": "edit a file"}})
		}
		if f.mode == "cancel" {
			return false, nil
		}
	case "shutdown":
		if f.mode == "shutdown_hang" {
			for {
				time.Sleep(time.Hour)
			}
		}
		return true, f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	default:
		return false, fmt.Errorf("unexpected SDK method %s", method)
	}
	return false, f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (f *deepseekFixture) acquire(sessionID string) error {
	directory := filepath.Join(f.home, "sessions", sessionID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(directory, "session.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Join(err, file.Close())
	}
	f.lock = file
	return nil
}

func (f *deepseekFixture) event(sessionID, kind string, data any) error {
	return f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{
		"sessionId": sessionID, "event": map[string]any{"type": kind, "data": data},
	}})
}

func (f *deepseekFixture) events(sessionID string) error {
	if err := f.event(sessionID, "agent/inbox/spliced", map[string]any{"target": "next-turn", "start": 0, "inserted": []map[string]string{{"id": "user-message"}}}); err != nil {
		return err
	}
	if err := f.event(sessionID, "turn/start", map[string]int{"turn": 1}); err != nil {
		return err
	}
	if err := f.event(sessionID, "agent/inbox/spliced", map[string]any{"target": "next-turn", "start": 0, "removedCount": 1, "inserted": []any{}}); err != nil {
		return err
	}
	if f.mode == "cancel" {
		if err := f.startChild(); err != nil {
			return err
		}
		return f.event(sessionID, "tool/call", map[string]string{"name": "started-child", "arguments": "{}"})
	}
	if f.mode == "child_assistant" {
		childID := "fixture-child-session"
		if err := f.encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "subagent.started", "params": map[string]string{"parentSessionId": sessionID, "childSessionId": childID}}); err != nil {
			return err
		}
		if err := f.event(childID, "assistant/message", map[string]any{"message": map[string]any{"content": []map[string]string{{"type": "text", "text": "CHILD_PRIVATE_BODY"}}}, "usage": map[string]int{"inputTokens": 5, "outputTokens": 2}}); err != nil {
			return err
		}
		if err := f.event(childID, "tool/call", map[string]string{"name": "mcp_child_probe", "arguments": "{}"}); err != nil {
			return err
		}
	}
	for _, call := range []struct{ name, args string }{{"edit", `{"path":"source.go"}`}, {"mcp_docs_search", `{}`}, {"load_skill", `{}`}} {
		if err := f.event(sessionID, "tool/call", map[string]string{"name": call.name, "arguments": call.args}); err != nil {
			return err
		}
	}
	message := map[string]any{
		"message": map[string]any{"content": []map[string]string{{"type": "text", "text": "answer"}}},
		"usage":   map[string]int{"inputTokens": 12, "outputTokens": 3, "cachedInputTokens": 4},
	}
	if f.mode == "child_assistant" {
		delete(message, "usage")
	}
	if err := f.event(sessionID, "assistant/message", message); err != nil {
		return err
	}
	if f.mode == "missing_terminal" || f.mode == "approval" {
		return nil
	}
	reason := map[string]any{"kind": "completed"}
	switch f.mode {
	case "aborted":
		reason = map[string]any{"kind": "aborted", "reason": map[string]string{"kind": "user"}}
	case "blocked", "max-tokens", "interrupted", "forked", "unknown-ending":
		reason = map[string]any{"kind": f.mode}
	}
	if f.mode == "turn_error" {
		reason = map[string]any{"kind": "error", "error": map[string]string{"code": "MISSING_CREDENTIAL", "message": "no configured credential"}}
	}
	return f.event(sessionID, "turn/end", map[string]any{"turn": 1, "reason": reason})
}

func (f *deepseekFixture) startChild() error {
	child := exec.Command("sleep", "30")
	child.Stdout, child.Stderr = io.Discard, io.Discard
	if err := child.Start(); err != nil {
		return err
	}
	f.child, f.childWait = child, make(chan error, 1)
	go func() { f.childWait <- child.Wait() }()
	path := os.Getenv("SUXUAN_DSH_TRACE") + ".pids"
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)), 0o600); err != nil {
		return err
	}
	f.childSignal, f.childSignalDone = make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(f.childSignal, syscall.SIGTERM)
	go func() {
		defer close(f.childSignalDone)
		<-f.childSignal
		if err := os.Stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	return nil
}

func (f *deepseekFixture) close() error {
	var result error
	if f.child != nil {
		signal.Stop(f.childSignal)
		select {
		case f.childSignal <- syscall.SIGTERM:
		default:
		}
		<-f.childSignalDone
		// The shared process-tree owner must signal the child too. The fixture
		// only reaps it; killing it here would hide a parent-only cancellation bug.
		<-f.childWait
	}
	if f.lock != nil {
		result = errors.Join(result, f.lock.Close())
	}
	return errors.Join(result, f.trace.Close())
}
