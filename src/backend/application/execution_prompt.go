package application

import (
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

// BuildExecutionPrompt assembles the provider execution prompt from task fields,
// context items, and resolved local artifact paths.
func BuildExecutionPrompt(title, description, expected string, bundle contextbundle.Bundle, artifactPaths map[identity.ArtifactID]string) string {
	sections := make([]string, 0, 8)
	appendSection := func(label, value string) {
		value = strings.TrimSpace(value)
		if value != "" {
			sections = append(sections, label+"\n"+value)
		}
	}
	appendSection("Task title:", title)
	appendSection("Task description:", description)
	appendSection("Expected output:", expected)
	appendSection("Context summary:", bundle.Summary)
	for _, item := range bundle.Items {
		value := strings.TrimSpace(item.Text)
		if item.ArtifactID != nil {
			if localPath := strings.TrimSpace(artifactPaths[*item.ArtifactID]); localPath != "" {
				value = strings.TrimSpace(value + "\nLocal artifact path: " + localPath)
			}
		}
		if value == "" && item.URI != "" {
			value = item.URI
		}
		if value != "" {
			sections = append(sections, fmt.Sprintf("Context %d - %s (%s):\n%s", item.Ordinal, item.Title, item.Kind, value))
		}
	}
	return strings.Join(sections, "\n\n")
}
