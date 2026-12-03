package chatroom

import (
	"errors"
	"testing"
)

func TestValidatePlanNodes(t *testing.T) {
	const root = "docs/.suxuan/session/"
	for _, tc := range []struct {
		name   string
		change func([]PlanNode)
	}{
		{"valid", nil},
		{"duplicate node", func(n []PlanNode) { n[1].ID = n[0].ID }},
		{"dependency cycle", func(n []PlanNode) { n[0].DependsOn = []string{"review"} }},
		{"unknown member", func(n []PlanNode) { n[1].AgentID = "absent" }},
		{"unknown dependency", func(n []PlanNode) { n[1].DependsOn = []string{"missing"} }},
		{"reviewer write permission", func(n []PlanNode) { n[1].Mode = ModeWriteShared }},
		{"unbounded return", func(n []PlanNode) { n[1].OnNeedsFix.MaxRounds = 3 }},
		{"return outside ancestry", func(n []PlanNode) { n[1].OnNeedsFix.ReturnToNodeID = "review" }},
		{"missing review return", func(n []PlanNode) { n[1].OnNeedsFix = nil }},
		{"duplicate output path", func(n []PlanNode) { n[1].OutputFile = root + "A.md" }},
		{"output path escape", func(n []PlanNode) { n[0].OutputFile = root + "../other/a.md" }},
		{"input path escape", func(n []PlanNode) { n[0].InputFiles = []string{"../secret"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes := []PlanNode{
				{ID: "analysis", Title: "Inspect", Task: "Analyze", AgentID: "a", Role: "analyst", Mode: ModeReadOnly, OutputFile: root + "a.md"},
				{ID: "review", Title: "Verify", Task: "Check results", AgentID: "b", Role: "verifier", Mode: ModeReadOnly, OutputFile: root + "b.md", DependsOn: []string{"analysis"}, OnNeedsFix: &LoopPolicy{ReturnToNodeID: "analysis", MaxRounds: 2}},
			}
			if tc.change != nil {
				tc.change(nodes)
			}
			err := ValidatePlanNodes("session", nodes, []RoomAgent{{ID: "a"}, {ID: "b"}}, 2)
			if tc.change == nil && err != nil || tc.change != nil && !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("validation error = %v", err)
			}
		})
	}
}
