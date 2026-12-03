// Package contextbundle defines the structured input attached to a task.
package contextbundle

import (
	"encoding/json"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

// ItemKind identifies the semantic type of one context item.
type ItemKind string

const (
	// KindFact is a known fact supplied by the originating agent or person.
	KindFact ItemKind = "fact"
	// KindAttempt records an action already performed by the originator.
	KindAttempt ItemKind = "attempt"
	// KindConstraint records an explicit execution constraint.
	KindConstraint ItemKind = "constraint"
	// KindGit records repository state.
	KindGit ItemKind = "git"
	// KindFileReference identifies a file without embedding its contents.
	KindFileReference ItemKind = "file_ref"
	// KindCode contains selected source text.
	KindCode ItemKind = "code"
	// KindToolResult contains a selected tool result.
	KindToolResult ItemKind = "tool_result"
	// KindArtifact references a binary or transferred file.
	KindArtifact ItemKind = "artifact"
)

// Bundle groups the context sent with a task.
type Bundle struct {
	ID        identity.BundleID `json:"id"`
	Summary   string            `json:"summary"`
	Items     []Item            `json:"items"`
	CreatedAt time.Time         `json:"created_at"`
}

// Item is one ordered piece of task context.
type Item struct {
	ID           string               `json:"id"`
	Ordinal      int                  `json:"ordinal"`
	Kind         ItemKind             `json:"kind"`
	Title        string               `json:"title"`
	Text         string               `json:"text,omitempty"`
	URI          string               `json:"uri,omitempty"`
	ArtifactID   *identity.ArtifactID `json:"artifact_id,omitempty"`
	MetadataJSON json.RawMessage      `json:"metadata,omitempty"`
}

// NewBundle constructs an immutable context bundle with a fresh identifier.
func NewBundle(summary string, items []Item, now time.Time) Bundle {
	return Bundle{
		ID:        identity.NewBundleID(),
		Summary:   summary,
		Items:     append([]Item(nil), items...),
		CreatedAt: now.UTC(),
	}
}
