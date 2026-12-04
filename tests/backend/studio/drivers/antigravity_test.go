package drivers_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestAntigravityThreeTurnsPreserveConversationAndCumulativeUsage(t *testing.T) {
	t.Parallel()
	driver, log := fixtureDriver(t, "antigravity", "success")
	request := agentruntime.TurnRequest{RoomAgentID: "room-agent-1", WorkingDir: t.TempDir(), Prompt: "  @真实引用\n\tprivate stdin prompt\r\nsecond line  \n", NoFileEditHint: true, Model: "test-model"}
	for range 3 {
		events := runSuccessfulTurn(t, driver, request)
		request.ProviderSessionID = events[0].ProviderSessionID
		if request.ProviderSessionID != "fixed-native-session" {
			t.Fatalf("session ID = %q", request.ProviderSessionID)
		}
		for _, event := range events {
			if event.Type == agentruntime.RawUsage && event.UsageKind != "session_cumulative" {
				t.Fatalf("cumulative usage mislabeled: %+v", event)
			}
		}
		if !strings.HasSuffix(events[0].NativeStorageHint, filepath.Join(".gemini", "antigravity-cli")) {
			t.Fatalf("native storage hint = %q", events[0].NativeStorageHint)
		}
	}
	records := readInvocations(t, log)
	if len(records) != 3 {
		t.Fatalf("native invocation count = %d, want 3", len(records))
	}
	for i, record := range records {
		var input struct {
			Event   string `json:"event"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(record.Input), &input); err != nil {
			t.Fatal(err)
		}
		if input.Event != "user" || input.Message.Content != request.Prompt || hasArgs(record.Args, request.Prompt) {
			t.Fatalf("stdin stream-json contract violated: %+v", record)
		}
		if !hasArgs(record.Args, "--input-format", "stream-json", "--output-format", "stream-json") || !hasArgs(record.Args, "--mode=plan") || !hasArgs(record.Args, "--model", "test-model") {
			t.Fatalf("stream or no-file-edit options missing: %v", record.Args)
		}
		if i == 0 && hasArgs(record.Args, "--conversation") || i > 0 && !hasArgs(record.Args, "--conversation", "fixed-native-session") {
			t.Fatalf("conversation identity not preserved: %v", record.Args)
		}
	}
}

func TestAntigravityResultDoesNotDuplicateStreamedTextWithWhitespaceDifferences(t *testing.T) {
	for _, mode := range []string{"result_whitespace", "result_only", "result_suffix"} {
		t.Run(mode, func(t *testing.T) {
			driver, _ := fixtureDriver(t, "antigravity", mode)
			var text string
			err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(event agentruntime.NormalizedStreamEvent) error {
				if event.Type == agentruntime.TextDelta {
					text += event.Text
				}
				return nil
			})
			want := "hello world"
			if mode == "result_suffix" {
				want += "!"
			}
			if err != nil || text != want {
				t.Fatalf("response repeated or lost: got=%q want=%q err=%v", text, want, err)
			}
		})
	}
}

func TestAntigravitySeparatesProgressFromNativeFinalResponse(t *testing.T) {
	driver, _ := fixtureDriver(t, "antigravity", "result_conflict")
	var text, final string
	err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(event agentruntime.NormalizedStreamEvent) error {
		if event.Type == agentruntime.TextDelta {
			text += event.Text
		}
		if event.Type == agentruntime.Completed {
			final = event.FinalText
		}
		return nil
	})
	if err != nil || final != "unrelated final answer" || text != "hello world" {
		t.Fatalf("conflicting result silently accepted: text=%q err=%v", text, err)
	}
}
