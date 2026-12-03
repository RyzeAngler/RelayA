package application

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// Leave Nodes empty when the addressees or their order require a host.
func buildAddressedPlan(plan *chatroom.ExecutionPlan, room chatroom.Room, members []chatroom.RoomAgent, mentions []MentionToken, body string, request DraftPlanRequest) {
	if len(members) == 1 {
		member := members[0]
		if slices.ContainsFunc(mentions, func(m MentionToken) bool { return !m.InLeadingPrefix }) {
			body = displayMentionText(request.EncodedText, mentions)
		}
		mentions = []MentionToken{{AgentID: member.ID, DisplayName: member.DisplayName, InLeadingPrefix: true}}
	}
	if len(mentions) == 0 {
		return
	}
	if !slices.ContainsFunc(mentions, func(m MentionToken) bool { return !m.InLeadingPrefix }) {
		plan.Summary = body
		plan.AutoConfirm = len(mentions) == 1
		plan.Nodes = addressedNodes(*plan, mentions, body, request.NoFileEditRequested)
		return
	}
	if len(mentions) != 2 || mentions[0].AgentID == mentions[1].AgentID {
		return
	}
	first, second, ok := handoffTasks(request.EncodedText)
	if !ok {
		return
	}

	nodes := addressedNodes(*plan, mentions, body, request.NoFileEditRequested)
	nodes[0].Task, nodes[1].Task = first, second
	nodes[0].Title, nodes[1].Title = first, second
	nodes[1].DependsOn = []string{nodes[0].ID}
	attachDependencyOutputs(nodes)
	if reviewTask.MatchString(second) {
		nodes[1].Role = "verifier"
		nodes[1].OnNeedsFix = &chatroom.LoopPolicy{ReturnToNodeID: nodes[0].ID, MaxRounds: room.MaxHandoffHops}
	}
	plan.Nodes = nodes
	plan.Summary = fmt.Sprintf("%s %s → %s %s", mentions[0].DisplayName, first, mentions[1].DisplayName, second)
}

// Convert only the validated tags. Text that looks like a tag inside a code
// block is part of the task and must be delivered verbatim.
func displayMentionText(text string, mentions []MentionToken) string {
	units := utf16.Encode([]rune(text))
	var result strings.Builder
	cursor := 0
	for _, token := range mentions {
		result.WriteString(string(utf16.Decode(units[cursor:token.Start])))
		result.WriteString("@")
		result.WriteString(token.DisplayName)
		cursor = token.End
	}
	result.WriteString(string(utf16.Decode(units[cursor:])))
	return result.String()
}

var handoffConnector = regexp.MustCompile(`[,，][ \t]*(?:再交给|然后交给|再由)[ \t]*$`)
var conditionalHandoff = regexp.MustCompile(`如果|假如|倘若|是否|除非|若|视情况|才交给`)
var reviewTask = regexp.MustCompile(`^(核验|复核|审核|评审|审查|验证)`)

// Recognize the explicit two-clause handoff drawn in the composer. Quoted,
// conditional, or longer requests are interpreted by the planning member.
func handoffTasks(text string) (string, string, bool) {
	if strings.ContainsAny(text, "\r\n`“”‘’「」『』\";；?!？！") || conditionalHandoff.MatchString(text) {
		return "", "", false
	}
	parts := encodedMention.Split(text, -1)
	if len(parts) != 3 {
		return "", "", false
	}
	switch strings.TrimSpace(parts[0]) {
	case "", "让", "请", "先让", "先请", "请先让":
	default:
		return "", "", false
	}
	connector := handoffConnector.FindStringIndex(parts[1])
	if connector == nil {
		return "", "", false
	}
	first := strings.TrimSpace(parts[1][:connector[0]])
	second := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[2]), "。"))
	if first == "" || second == "" || strings.ContainsAny(first+second, "，,。") {
		return "", "", false
	}
	return first, second, true
}

// Consecutive leading mentions produce independent nodes. A single address
// retains normal worker permissions unless the caller requests read-only work.
func addressedNodes(plan chatroom.ExecutionPlan, mentions []MentionToken, task string, readOnly bool) []chatroom.PlanNode {
	role, mode := "analyst", chatroom.ModeReadOnly
	if plan.AutoConfirm && !readOnly {
		role, mode = "developer", chatroom.ModeWriteShared
	}
	nodes := make([]chatroom.PlanNode, 0, len(mentions))
	seen := make(map[string]bool, len(mentions))
	for _, mention := range mentions {
		if seen[mention.AgentID] {
			continue
		}
		seen[mention.AgentID] = true
		nodeID := fmt.Sprintf("n%d", len(nodes)+1)
		nodes = append(nodes, chatroom.PlanNode{
			ID: nodeID, Title: mention.DisplayName, AgentID: mention.AgentID,
			Role: role, Mode: mode, Task: task, Status: chatroom.NodeStatusPending,
			DependsOn: []string{}, InputFiles: []string{},
			OutputFile: path.Join("docs/.suxuan", plan.SessionID, plan.ID+"-"+nodeID+".md"),
		})
	}
	return nodes
}
