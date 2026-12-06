package application

import (
	"regexp"

	"strings"
	"unicode/utf16"
)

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

// Recognize the explicit two-clause handoff drawn in the composer. Quoted,
// conditional, or longer requests are interpreted by the room host.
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
