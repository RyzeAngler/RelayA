package application

import (
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func memberDirectory(sessionID string, member chatroom.RoomAgent) string {
	return path.Join("docs", ".suxuan", sessionID, member.ArtifactDir)
}

// The file name stays meaningful when a person opens the project outside Studio.
func taskFile(dir, task string, reserved map[string]bool) string {
	var name []rune
	for _, r := range task {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			name = append(name, r)
		}
		if len(name) >= 24 {
			break
		}
	}
	if len(name) == 0 {
		name = []rune("交付")
	}
	stem := path.Join(dir, string(name))
	file := stem + ".md"
	for version := 2; reserved[strings.ToLower(file)]; version++ {
		file = fmt.Sprintf("%s-%d.md", stem, version)
	}
	reserved[strings.ToLower(file)] = true
	return file
}
