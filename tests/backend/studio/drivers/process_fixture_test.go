package drivers_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain doubles as a native CLI fixture. The production drivers execute this
// binary directly, with their actual argv/stdin/environment and process groups.
func TestMain(m *testing.M) {
	if os.Getenv("SUXUAN_DRIVER_FIXTURE") == "1" {
		os.Exit(runFixture())
	}
	os.Exit(m.Run())
}

type invocationRecord struct {
	Args        []string `json:"args"`
	Input       string   `json:"input"`
	CodexHome   string   `json:"codex_home"`
	DSHHome     string   `json:"dsh_home"`
	HubToken    string   `json:"hub_token,omitempty"`
	StudioToken string   `json:"studio_token,omitempty"`
}

func runFixture() int {
	if os.Getenv("SUXUAN_FIXTURE_CHILD") == "1" {
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		<-signals
		return 0
	}
	args, mode := os.Args[1:], os.Getenv("SUXUAN_FIXTURE_MODE")
	if len(args) == 1 && args[0] == "--version" {
		if mode == "version_error" {
			fmt.Fprintln(os.Stderr, "fixture version probe failed")
			return 3
		}
		fmt.Println("fixture-cli 1.0.0")
		return 0
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if err := logInvocation(invocationRecord{args, string(input), os.Getenv("CODEX_HOME"), os.Getenv("DSH_HOME"), os.Getenv("SUXUAN_API_TOKEN"), os.Getenv("SUXUAN_STUDIO_API_TOKEN")}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if mode == "invalid_json" {
		fmt.Println("{broken-json")
		return 0
	}
	if mode == "cancel" || mode == "cancel_exit" {
		code := runCancellationFixture()
		if mode == "cancel_exit" && code == 0 {
			return 130
		}
		return code
	}
	if os.Getenv("SUXUAN_FIXTURE_PROVIDER") == "antigravity" {
		emitAntigravityFixture(mode)
	} else {
		emitCodexFixture(mode)
	}
	if mode == "nonzero" {
		fmt.Fprintln(os.Stderr, "fixture execution failed after output")
		return 7
	}
	return 0
}

func logInvocation(record invocationRecord) error {
	file, err := os.OpenFile(os.Getenv("SUXUAN_FIXTURE_LOG"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	writeErr := json.NewEncoder(file).Encode(record)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func emitCodexFixture(mode string) {
	id := "fixed-native-session"
	if mode == "drift" {
		id = "unexpected-new-session"
	}
	if mode != "missing_session" {
		fmt.Printf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", id)
	}
	fmt.Println(`{"type":"item.updated","item":{"id":"text-1","type":"agent_message","text":"hello"}}`)
	fmt.Println(`{"type":"item.completed","item":{"id":"text-1","type":"agent_message","text":"hello world"}}`)
	fmt.Println(`{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"src/change.go","kind":"update"}]}}`)
	fmt.Println(`{"type":"item.completed","item":{"type":"mcp_tool_call","server":"studio","tool":"read_consensus"}}`)
	fmt.Println(`{"type":"skill.loaded","name":"golang-context","detail":{"raw":"kept"}}`)
	if mode == "failed" {
		fmt.Println(`{"type":"turn.failed","error":{"message":"upstream denied"}}`)
	} else if mode != "missing_terminal" {
		fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":20,"output_tokens":10}}`)
	}
}

func emitAntigravityFixture(mode string) {
	id := "fixed-native-session"
	if mode == "drift" {
		id = "unexpected-new-session"
	}
	if mode != "missing_session" {
		fmt.Printf("{\"event\":\"init\",\"conversation_id\":%q,\"init\":{\"cwd\":\"fixture\"}}\n", id)
	}
	if mode == "denied_action" || mode == "denied_action_hang" {
		fmt.Println(`{"event":"result","result":{"status":"SUCCESS","response":"","denied_actions":[{"action":"command","display_name":"Bash"}]}}`)
		fmt.Fprintln(os.Stderr, "provider permission setup advice")
		if mode == "denied_action_hang" {
			time.Sleep(time.Minute)
		}
		return
	}
	if mode != "result_only" {
		fmt.Println(`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"hello "}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"world"}}`)
	}
	fmt.Println(`{"event":"step_update","step_update":{"step_type":"tool_call","tool_info":{"name":"edit_file","parameters":{"file_path":"src/change.go"},"output":"modified"}}}`)
	fmt.Println(`{"event":"step_update","step_update":{"step_type":"mcp_tool_call","tool_name":"mcp.studio.read_consensus"}}`)
	fmt.Println(`{"event":"skill_loaded","skill":{"name":"golang-context"}}`)
	if mode == "failed" {
		fmt.Println(`{"event":"result","result":{"status":"ERROR","error":"upstream denied"}}`)
	} else if mode != "missing_terminal" {
		response := "hello world"
		if mode == "result_whitespace" {
			response = "\n hello   world\n"
		}
		if mode == "result_suffix" {
			response += "!"
		}
		if mode == "result_conflict" {
			response = "unrelated final answer"
		}
		fmt.Printf("{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":%q,\"usage\":{\"input_tokens\":120,\"output_tokens\":12,\"num_turns\":3}}}\n", response)
	}
}

func runCancellationFixture() int {
	child := exec.Command(os.Args[0])
	child.Env = append(os.Environ(), "SUXUAN_FIXTURE_CHILD=1")
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if err := os.WriteFile(os.Getenv("SUXUAN_FIXTURE_PIDS"), []byte(fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if os.Getenv("SUXUAN_FIXTURE_PROVIDER") == "antigravity" {
		fmt.Println(`{"event":"init","conversation_id":"fixed-native-session"}`)
	} else {
		fmt.Println(`{"type":"thread.started","thread_id":"fixed-native-session"}`)
	}
	<-signals
	if err := child.Wait(); err != nil && !strings.Contains(err.Error(), "signal") {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return 0
}
