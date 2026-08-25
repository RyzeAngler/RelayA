// Package result defines structured task results and their items.
package result

import (
	"encoding/json"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

// ItemKind identifies the semantic type of one result item.
type ItemKind string

const (
	// KindEvidence records evidence supporting the result.
	KindEvidence ItemKind = "evidence"
	// KindChange records a proposed or applied change.
	KindChange ItemKind = "change"
	// KindRecommendation records a follow-up recommendation.
	KindRecommendation ItemKind = "recommendation"
	// KindArtifact references a result artifact.
	KindArtifact ItemKind = "artifact"
)

// Bundle is the structured result of one task attempt.
type Bundle struct {
	ID             identity.BundleID  `json:"id"`
	AttemptID      identity.AttemptID `json:"attempt_id"`
	Summary        string             `json:"summary"`
	StructuredJSON json.RawMessage    `json:"structured_json,omitempty"`
	Items          []Item             `json:"items"`
	CreatedAt      time.Time          `json:"created_at"`
}

// Item is one ordered result detail.
type Item struct {
	ID         string               `json:"id"`
	Ordinal    int                  `json:"ordinal"`
	Kind       ItemKind             `json:"kind"`
	Title      string               `json:"title"`
	Content    string               `json:"content"`
	ArtifactID *identity.ArtifactID `json:"artifact_id,omitempty"`
}
