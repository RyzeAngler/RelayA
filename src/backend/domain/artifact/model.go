// Package artifact defines durable task files and their transfer state.
package artifact

import (
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

type Status string

const (
	StatusReady     Status = "ready"
	StatusReceiving Status = "receiving"
	StatusFailed    Status = "failed"
)

// Artifact describes one content-addressed file stored by a Hub. Path is a
// local implementation detail and is never serialized into Hub envelopes.
type Artifact struct {
	ID            identity.ArtifactID
	OwnerPersonID identity.PersonID
	TaskID        *identity.TaskID
	Name          string
	MIMEType      string
	SizeBytes     int64
	SHA256        string
	Path          string
	Status        Status
	CreatedAt     time.Time
	UpdatedAt     time.Time
}
