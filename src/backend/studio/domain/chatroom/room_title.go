package chatroom

import (
	"regexp"
	"strings"
)

// EncodedMentionPattern matches the member ID and display name stored by the composer.
const EncodedMentionPattern = `@\{([a-zA-Z0-9_-]+):([^}\r\n]+)\}`

var memberMention = regexp.MustCompile(EncodedMentionPattern)

// Only an empty stored title is eligible for automatic naming.
func DisplayRoomTitle(stored string) string {
	if stored == "" {
		return "新会话"
	}
	return stored
}

func TitleFromMessage(content string) string {
	visible := memberMention.ReplaceAllString(content, "@${2}")
	title := []rune(strings.Join(strings.Fields(visible), " "))
	return string(title[:min(32, len(title))])
}
