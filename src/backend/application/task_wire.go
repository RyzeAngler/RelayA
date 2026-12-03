package application

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

func bindTaskContextArtifacts(ctx context.Context, repos Repositories, taskID identity.TaskID, ownerPersonID identity.PersonID, items []contextbundle.Item, now time.Time) error {
	seen := make(map[identity.ArtifactID]struct{})
	for _, item := range items {
		if item.ArtifactID == nil {
			continue
		}
		if item.Kind != contextbundle.KindArtifact {
			return fmt.Errorf("context item %q has an artifact id but is not an artifact", item.Title)
		}
		if _, exists := seen[*item.ArtifactID]; exists {
			continue
		}
		seen[*item.ArtifactID] = struct{}{}
		value, err := repos.Artifacts.Get(ctx, *item.ArtifactID)
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("context artifact %s is not registered: %w", *item.ArtifactID, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("load context artifact %s: %w", *item.ArtifactID, err)
		}
		if value.OwnerPersonID != ownerPersonID || value.Status != artifact.StatusReady {
			return fmt.Errorf("context artifact %s is not owned by the task origin or ready", value.ID)
		}
		if value.TaskID != nil {
			return fmt.Errorf("context artifact %s is already bound to task %s", value.ID, *value.TaskID)
		}
		value.TaskID = new(taskID)
		value.UpdatedAt = now.UTC()
		if err := repos.Artifacts.Update(ctx, value); err != nil {
			return fmt.Errorf("bind context artifact %s to task %s: %w", value.ID, taskID, err)
		}
	}
	return nil
}

func persistResultArtifacts(ctx context.Context, repos Repositories, current *task.Task, bundle result.Bundle, values []artifact.Artifact) error {
	declared := make(map[identity.ArtifactID]struct{}, len(values))
	for index := range values {
		value := values[index]
		if value.ID == "" || value.OwnerPersonID != current.TargetPersonID || value.TaskID == nil || *value.TaskID != current.ID || value.Status != artifact.StatusReady {
			return fmt.Errorf("result artifact %q has invalid ownership or state", value.ID)
		}
		if value.Path == "" || !filepath.IsAbs(value.Path) || value.SizeBytes < 0 || len(value.SHA256) != 64 || value.Name == "" || value.MIMEType == "" {
			return fmt.Errorf("result artifact %q has invalid metadata", value.ID)
		}
		if _, err := hex.DecodeString(value.SHA256); err != nil {
			return fmt.Errorf("result artifact %q has invalid sha-256: %w", value.ID, err)
		}
		if _, exists := declared[value.ID]; exists {
			return fmt.Errorf("result artifact %q is declared more than once", value.ID)
		}
		declared[value.ID] = struct{}{}
		if err := repos.Artifacts.Insert(ctx, &value); err != nil {
			return fmt.Errorf("persist result artifact %s: %w", value.ID, err)
		}
	}
	for _, item := range bundle.Items {
		if item.ArtifactID == nil && item.Kind == result.KindArtifact {
			return fmt.Errorf("result item %s is an artifact without an artifact id", item.ID)
		}
		if item.ArtifactID == nil {
			continue
		}
		if *item.ArtifactID == "" {
			return fmt.Errorf("result item %s has an empty artifact id", item.ID)
		}
		if item.Kind != result.KindArtifact {
			return fmt.Errorf("result item %s references an artifact without artifact kind", item.ID)
		}
		if _, exists := declared[*item.ArtifactID]; !exists {
			return fmt.Errorf("result item %s references an unregistered artifact %s", item.ID, *item.ArtifactID)
		}
	}
	if len(declared) != countResultArtifacts(bundle.Items) {
		return errors.New("result contains an artifact that is not referenced by an item")
	}
	return nil
}

func countResultArtifacts(items []result.Item) int {
	count := 0
	seen := make(map[identity.ArtifactID]struct{})
	for _, item := range items {
		if item.ArtifactID == nil {
			continue
		}
		if _, exists := seen[*item.ArtifactID]; exists {
			continue
		}
		seen[*item.ArtifactID] = struct{}{}
		count++
	}
	return count
}

func enqueueTerminalReturn(ctx context.Context, repos Repositories, value *task.Task) error {
	if repos.Returns == nil || value == nil {
		return nil
	}
	return repos.Returns.EnqueueTerminal(ctx, value)
}

func newTaskEvent(t *task.Task, eventType, actorType, actorID string, payload json.RawMessage, now time.Time) *event.Event {
	return event.New(t.ID, t.TraceID, t.Revision, eventType, actorType, actorID, payload, now)
}

func newTaskWire(peerHubID identity.HubID, messageType hubprotocol.MessageType, t *task.Task, bundle contextbundle.Bundle, now time.Time) (wire.Message, error) {
	sanitizedBundle, err := sanitizeWireContext(bundle)
	if err != nil {
		return wire.Message{}, err
	}
	payload, err := json.Marshal(wire.TaskStatePayload{Task: t, Context: &sanitizedBundle})
	if err != nil {
		return wire.Message{}, err
	}
	return wire.NewOutbound(peerHubID, string(messageType), string(t.ID), t.Revision, payload, now), nil
}

func sanitizeWireContext(bundle contextbundle.Bundle) (contextbundle.Bundle, error) {
	sanitized := bundle
	sanitized.Items = append([]contextbundle.Item(nil), bundle.Items...)
	for index := range sanitized.Items {
		item := &sanitized.Items[index]
		if item.ArtifactID != nil && item.Kind != contextbundle.KindArtifact {
			return contextbundle.Bundle{}, fmt.Errorf("context item %q has an artifact id but is not an artifact", item.Title)
		}
		if item.Kind != contextbundle.KindArtifact {
			continue
		}
		if item.ArtifactID == nil {
			return contextbundle.Bundle{}, fmt.Errorf("artifact context item %q must reference a registered artifact", item.Title)
		}
		// Artifact content is transferred through the file protocol. Never put
		// the originating machine's URI, text annotation, or path-shaped
		// metadata on the Hub wire.
		item.Text = ""
		item.URI = ""
		var metadata struct {
			FileID       string `json:"file_id,omitempty"`
			Name         string `json:"name,omitempty"`
			MIMEType     string `json:"mime_type,omitempty"`
			SizeBytes    int64  `json:"size_bytes,omitempty"`
			SHA256       string `json:"sha256,omitempty"`
			Availability string `json:"availability,omitempty"`
		}
		if len(item.MetadataJSON) > 0 {
			if err := json.Unmarshal(item.MetadataJSON, &metadata); err != nil {
				return contextbundle.Bundle{}, fmt.Errorf("artifact context item %q has invalid metadata: %w", item.Title, err)
			}
		}
		metadata.FileID = string(*item.ArtifactID)
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return contextbundle.Bundle{}, err
		}
		item.MetadataJSON = encoded
	}
	return sanitized, nil
}

func newTaskWireForHub(ctx context.Context, repos Repositories, hubID identity.HubID, t *task.Task, messageType hubprotocol.MessageType, record *event.Event, now time.Time) (wire.Message, error) {
	state := wire.TaskStatePayload{Task: t, Event: record}
	if t.CurrentAttemptID != nil {
		attempt, err := repos.Attempts.Get(ctx, *t.CurrentAttemptID)
		if err != nil {
			return wire.Message{}, fmt.Errorf("load attempt %s for task %s wire message: %w", *t.CurrentAttemptID, t.ID, err)
		}
		wireAttempt := *attempt
		wireAttempt.LocalWorkingDir = ""
		state.Attempt = &wireAttempt
		if attempt.SessionID != nil {
			session, sessionErr := repos.Sessions.Get(ctx, *attempt.SessionID)
			if sessionErr != nil {
				return wire.Message{}, fmt.Errorf("load session %s for task %s wire message: %w", *attempt.SessionID, t.ID, sessionErr)
			}
			wireSession := *session
			wireSession.CWD = ""
			wireSession.PID = 0
			state.Session = &wireSession
		}
	}
	if t.ResultBundleID != nil {
		bundle, err := repos.Results.Get(ctx, *t.ResultBundleID)
		if err != nil {
			return wire.Message{}, fmt.Errorf("load result %s for task %s wire message: %w", *t.ResultBundleID, t.ID, err)
		}
		state.Result = &bundle
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return wire.Message{}, err
	}
	return wire.NewOutbound(hubID, string(messageType), string(t.ID), t.Revision, payload, now), nil
}
