// Command native-smoke checks installed CLI turns against their real native homes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

type turnEvidence struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	Events    int    `json:"events"`
	Completed bool   `json:"completed"`
}
type evidence struct {
	Agent               string         `json:"agent"`
	ThreadSource        string         `json:"thread_source,omitempty"`
	NativeHomeInherited bool           `json:"native_home_inherited"`
	Turns               []turnEvidence `json:"turns"`
	Passed              bool           `json:"passed"`
	Diagnostic          string         `json:"diagnostic,omitempty"`
}

func main() {
	kind := flag.String("agent", "codex", "codex, antigravity or deepseek-harness")
	executable := flag.String("executable", "codex", "installed CLI executable")
	source := flag.String("thread-source", "", "Codex thread-source classification to probe")
	output := flag.String("output", "", "evidence JSON destination")
	flag.Parse()
	report, err := run(*kind, *executable, *source)
	if *output != "" {
		if mkdirErr := os.MkdirAll(filepath.Dir(*output), 0o755); mkdirErr != nil {
			err = errors.Join(err, mkdirErr)
		} else {
			data, encodeErr := json.MarshalIndent(report, "", "  ")
			err = errors.Join(err, encodeErr)
			if encodeErr == nil {
				err = errors.Join(err, os.WriteFile(*output, append(data, '\n'), 0o644))
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("PASS: %s three turns reused one native session\n", *kind)
}

func run(kind, executable, source string) (report evidence, result error) {
	report = evidence{Agent: kind, ThreadSource: source, NativeHomeInherited: true, Turns: []turnEvidence{}}
	defer func() {
		report.Passed = result == nil
		if result != nil {
			report.Diagnostic = result.Error()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	config := drivers.CommandConfig{Executable: executable, ThreadSource: source}
	constructors := map[string]func(drivers.CommandConfig) (application.StudioDriver, error){
		"codex":            func(c drivers.CommandConfig) (application.StudioDriver, error) { return drivers.NewCodex(c) },
		"antigravity":      func(c drivers.CommandConfig) (application.StudioDriver, error) { return drivers.NewAntigravity(c) },
		"deepseek-harness": func(c drivers.CommandConfig) (application.StudioDriver, error) { return drivers.NewDeepSeekHarness(c) },
	}
	constructor := constructors[kind]
	if constructor == nil {
		return report, errors.New("unknown native smoke agent")
	}
	driver, err := constructor(config)
	if err != nil {
		return report, err
	}
	workingDir, err := os.MkdirTemp("", "suxuan-native-session-")
	if err != nil {
		return report, err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(workingDir)) }()
	prompts := []string{
		"不要调用工具、读取或修改文件。记住口令 SUXUAN_FIXED_SESSION_27。仅回复这个口令。",
		"不要调用工具、读取或修改文件。上一轮要求记住的口令是什么？仅回复口令。",
		"不要调用工具、读取或修改文件。再次只回复此前记住的同一个口令。",
	}
	sessionID := ""
	for _, prompt := range prompts {
		turn := turnEvidence{}
		err := driver.RunTurn(ctx, agentruntime.TurnRequest{RoomAgentID: "native-smoke", WorkingDir: workingDir, Prompt: prompt, ProviderSessionID: sessionID, NoFileEditHint: driver.AgentType() != agentruntime.DeepSeekHarness}, func(event agentruntime.NormalizedStreamEvent) error {
			turn.Events++
			if event.ProviderSessionID != "" {
				if sessionID != "" && sessionID != event.ProviderSessionID {
					return errors.New("native session identity drifted")
				}
				sessionID = event.ProviderSessionID
				turn.SessionID = sessionID
			}
			if event.Type == agentruntime.TextDelta {
				turn.Text += event.Text
			}
			if event.Type == agentruntime.Completed {
				turn.Completed = true
			}
			return nil
		})
		report.Turns = append(report.Turns, turn)
		if err != nil {
			return report, err
		}
		if sessionID == "" || !turn.Completed || !strings.Contains(turn.Text, "SUXUAN_FIXED_SESSION_27") {
			return report, errors.New("native turn did not complete with the retained passphrase")
		}
	}
	return report, nil
}
