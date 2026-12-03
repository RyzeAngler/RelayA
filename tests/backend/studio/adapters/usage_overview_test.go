package adapters_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const referenceID = "reference-adapter"
const referenceLabel = "Suxuan Reference Adapter"

func referenceOutput(frames []frame, prompt, root string) error {
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	var text strings.Builder
	var inspected bool
	reports := 0
	for _, event := range frames {
		switch event.Type {
		case "tool_step":
			if event.Name == "inspect-project" {
				var evidence struct {
					Root      string `json:"working_dir"`
					Directory bool
				}
				if err := json.Unmarshal(event.Raw, &evidence); err != nil {
					return err
				}
				if evidence.Root != canonical || !evidence.Directory {
					return fmt.Errorf("reference inspected %q (directory=%t), want %q", evidence.Root, evidence.Directory, canonical)
				}
				inspected = true
			}
		case "text_delta":
			text.WriteString(event.Text)
		case "raw_usage":
			reports++
			if event.UsageKind != "single_request" {
				return fmt.Errorf("reference usage kind = %q, want single_request", event.UsageKind)
			}
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(event.Raw, &payload); err != nil {
				return err
			}
			if nested, ok := payload["usage"]; ok {
				payload = nil
				if err := json.Unmarshal(nested, &payload); err != nil {
					return err
				}
			}
			for _, aliases := range [][]string{{"input_tokens", "prompt_tokens", "inputTokens", "promptTokens"}, {"output_tokens", "completion_tokens", "outputTokens"}} {
				found := false
				for _, key := range aliases {
					if value, exists := payload[key]; exists {
						if string(value) != "0" {
							return fmt.Errorf("reference %s = %s, want zero", key, value)
						}
						found = true
					}
				}
				if !found {
					return fmt.Errorf("reference usage omitted %s", aliases[0])
				}
			}
		}
	}
	if !inspected || reports != 1 || !strings.Contains(text.String(), prompt) {
		return fmt.Errorf("reference output: root tool=%t, reports=%d, echoed current prompt=%t", inspected, reports, strings.Contains(text.String(), prompt))
	}
	return nil
}

func expectUsage(t *testing.T, server *daemon, label string, installed bool, requests int64) {
	t.Helper()
	overview := api[struct{ Agents []map[string]json.RawMessage }](t, server, "GET", "/usage/overview", nil, 200)
	var matches int
	for _, row := range overview.Agents {
		if field[string](t, row, "agent_type") != referenceID {
			continue
		}
		matches++
		if name := field[string](t, row, "display_name"); name != label {
			t.Errorf("overview display_name = %q, want %q", name, label)
		}
		if got := field[bool](t, row, "installed"); got != installed {
			t.Errorf("installed = %t, want %t", got, installed)
		}
		if count := field[int64](t, row, "requests"); count != requests {
			t.Errorf("usage records = %d, want %d", count, requests)
		}
		if requests > 0 && field[string](t, row, "usage_granularity") != "single_request" {
			t.Error("expected single_request accounting in overview")
		}
		for _, key := range []string{"total_input_tokens", "output_tokens", "reasoning_tokens", "total_tokens"} {
			if tokens := field[int64](t, row, key); tokens != 0 {
				t.Errorf("%s = %d; offline reference consumes zero LLM tokens", key, tokens)
			}
		}
	}
	if matches != 1 {
		t.Fatalf("overview has %d rows for %s, want one", matches, referenceID)
	}
}

func TestReferenceUsageOverviewActiveNameThenHistoricalID(t *testing.T) {
	lab := newLab(t)
	installed := official(t, lab)
	server := lab.start(t)
	active := entry(t, catalog(t, server, false), referenceID)
	if got := field[string](t, active, "display_name"); got != referenceLabel {
		t.Fatalf("reference display_name = %q, want %q", got, referenceLabel)
	}
	expectUsage(t, server, referenceLabel, true, 0)
	ch := addMember(t, server, newRoom(t, server), referenceID)
	for count := int64(1); count <= 2; count++ {
		prompt := "echo-" + unique()
		user := submitText(t, server, ch, prompt)
		reply := result(t, server, ch, user.Seq, "completed")
		check(t, referenceOutput(reply.Trace, prompt, lab.project))
		memberState(t, server, ch, "idle")
		expectUsage(t, server, referenceLabel, true, count)
	}
	newLabel := "Renamed offline reference " + unique()
	rewrite(t, installed, func(manifest obj) { manifest["display_name"] = newLabel })
	if got := field[string](t, entry(t, catalog(t, server, true), referenceID), "display_name"); got != newLabel {
		t.Fatalf("refreshed catalog display_name = %q, want %q", got, newLabel)
	}
	expectUsage(t, server, newLabel, true, 2)
	check(t, os.Rename(installed, filepath.Join(lab.base, "removed-reference")))
	if len(entries(t, catalog(t, server, true), referenceID)) != 0 {
		t.Fatal("removed reference still in refreshed active catalog")
	}
	expectUsage(t, server, referenceID, false, 2)
}
