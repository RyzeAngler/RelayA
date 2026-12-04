package drivers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestAntigravityReportsDeniedActionWithoutAReply(t *testing.T) {
	for _, response := range []string{"", "已读取 README 并完成核验"} {
		result, err := json.Marshal(map[string]any{
			"event": "result",
			"result": map[string]any{"status": "SUCCESS", "response": response,
				"denied_actions": []any{map[string]string{"action": "command", "display_name": "Bash"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var reply strings.Builder
		stream := turnStream{initialized: true, texts: map[string]string{}, emit: func(event agentruntime.NormalizedStreamEvent) error {
			reply.WriteString(event.Text)
			return nil
		}}
		err = parseAntigravity(result, &stream)
		if response == "" {
			if err != nil || stream.terminalErr == nil || !strings.Contains(stream.terminalErr.Error(), "Bash 操作被拒绝") || !stream.terminal {
				t.Fatalf("lost denied action: err=%v terminalErr=%v terminal=%t", err, stream.terminalErr, stream.terminal)
			}
		} else if err != nil || stream.terminalErr != nil || !stream.terminal || reply.String() != response {
			t.Fatalf("valid reply with a denied action: err=%v completed=%t reply=%q", err, stream.terminal, reply.String())
		}
	}
}
