package chatroom

import (
	_ "embed"
	"strings"

	"github.com/google/uuid"
)

// StageDeliveryTemplate is the file contract supplied to a new agent session.
//
//go:embed stage_delivery.md
var StageDeliveryTemplate string

type DeliveryRef struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

func IsFileSession(sessionID string) bool {
	id, err := uuid.Parse(sessionID)
	return err == nil && id.String() == sessionID
}

// StageSections and template placeholders come from the same source as the prompt.
func StageSections() []string {
	var titles []string
	for line := range strings.SplitSeq(StageDeliveryTemplate, "\n") {
		if title, ok := strings.CutPrefix(line, "## "); ok {
			titles = append(titles, title)
		}
	}
	return titles
}
