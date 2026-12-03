package application

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// Offsets use UTF-16 code units, matching browser selection and string indices.
type MentionToken struct {
	AgentID         string `json:"agent_id"`
	DisplayName     string `json:"display_name"`
	Start           int    `json:"start"`
	End             int    `json:"end"`
	InLeadingPrefix bool   `json:"in_leading_prefix"`
}

var encodedMention = regexp.MustCompile(chatroom.EncodedMentionPattern)

var mentionNewlines = regexp.MustCompile(`[\r\n]+`)

func parsePlanMentions(input string, submitted []MentionToken, members []chatroom.RoomAgent) ([]MentionToken, string, error) {
	known := make(map[string]string, len(members))
	for _, member := range members {
		known[member.ID] = mentionNewlines.ReplaceAllString(strings.ReplaceAll(member.DisplayName, "}", "｝"), " ")
	}
	var tokens []MentionToken
	var fence string
	offset, prefixBytes := 0, 0
	leading := true
	for line := range strings.SplitAfterSeq(input, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		marker := markdownFence(trimmed)
		if fence != "" || marker != "" {
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(marker, fence) && strings.TrimSpace(trimmed[len(marker):]) == "" {
				fence = ""
			}
			offset += utf16Length(line)
			leading = false
			continue
		}
		cursor := 0
		for _, match := range encodedMention.FindAllStringSubmatchIndex(line, -1) {
			gap := line[cursor:match[0]]
			leading = leading && strings.Trim(gap, " \t") == ""
			offset += utf16Length(gap)
			end := offset + utf16Length(line[match[0]:match[1]])
			token := MentionToken{AgentID: line[match[2]:match[3]], DisplayName: line[match[4]:match[5]], Start: offset, End: end, InLeadingPrefix: leading}
			label, found := known[token.AgentID]
			if found && token.DisplayName != label {
				return nil, "", fmt.Errorf("%w: 成员名称已改变，请重新选择该成员", chatroom.ErrInvalidArgument)
			}
			if !found {
				return nil, "", fmt.Errorf("%w: 引用的成员已离开房间", chatroom.ErrInvalidArgument)
			}
			tokens = append(tokens, token)
			if leading {
				prefixBytes = match[1]
			}
			offset = end
			cursor = match[1]
		}
		offset += utf16Length(line[cursor:])
		leading = false
	}
	if len(submitted) > 0 && !slices.Equal(tokens, submitted) {
		return nil, "", fmt.Errorf("%w: 成员标签与消息内容不一致", chatroom.ErrInvalidArgument)
	}
	body := strings.TrimSpace(input[prefixBytes:])
	if body == "" {
		return nil, "", fmt.Errorf("%w: 请填写任务内容", chatroom.ErrInvalidArgument)
	}
	return tokens, body, nil
}

func markdownFence(line string) string {
	if len(line) < 3 || line[0] != '`' && line[0] != '~' {
		return ""
	}
	width := 1
	for width < len(line) && line[width] == line[0] {
		width++
	}
	if width < 3 {
		return ""
	}
	return line[:width]
}

func utf16Length(value string) int {
	length := 0
	for _, character := range value {
		length += utf16.RuneLen(character)
	}
	return length
}
