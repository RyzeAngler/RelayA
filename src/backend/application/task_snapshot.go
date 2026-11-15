package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

// buildTaskSnapshot reads every durable part of a task aggregate. Wire rows
// are deliberately not consulted because they are delivery state, not the
// source of truth for the aggregate.
func buildTaskSnapshot(ctx context.Context, repos Repositories, taskID identity.TaskID) (wire.TaskStatePayload, error) {
	value, err := repos.Tasks.Get(ctx, taskID)
	if err != nil {
		return wire.TaskStatePayload{}, fmt.Errorf("load task %s for snapshot: %w", taskID, err)
	}
	if value.ContextBundleID == "" {
		return wire.TaskStatePayload{}, fmt.Errorf("task %s has no context bundle", taskID)
	}

	bundle, err := repos.Contexts.Get(ctx, value.ContextBundleID)
	if err != nil {
		return wire.TaskStatePayload{}, fmt.Errorf("load context %s for task %s snapshot: %w", value.ContextBundleID, taskID, err)
	}
	sanitizedBundle, err := sanitizeWireContext(bundle)
	if err != nil {
		return wire.TaskStatePayload{}, fmt.Errorf("sanitize context %s for task %s snapshot: %w", bundle.ID, taskID, err)
	}
	record, err := repos.Events.Get(ctx, taskID, value.Revision)
	if err != nil {
		return wire.TaskStatePayload{}, fmt.Errorf("load task %s revision %d event for snapshot: %w", taskID, value.Revision, err)
	}

	snapshot := wire.TaskStatePayload{Task: value, Context: &sanitizedBundle, Event: record}
	if value.CurrentAttemptID != nil {
		attempt, attemptErr := repos.Attempts.Get(ctx, *value.CurrentAttemptID)
		if attemptErr != nil {
			return wire.TaskStatePayload{}, fmt.Errorf("load attempt %s for task %s snapshot: %w", *value.CurrentAttemptID, taskID, attemptErr)
		}
		if attempt.TaskID != value.ID {
			return wire.TaskStatePayload{}, fmt.Errorf("attempt %s does not belong to task %s", attempt.ID, taskID)
		}
		wireAttempt := *attempt
		wireAttempt.LocalWorkingDir = ""
		snapshot.Attempt = &wireAttempt
		if attempt.SessionID != nil {
			session, sessionErr := repos.Sessions.Get(ctx, *attempt.SessionID)
			if sessionErr != nil {
				return wire.TaskStatePayload{}, fmt.Errorf("load session %s for task %s snapshot: %w", *attempt.SessionID, taskID, sessionErr)
			}
			if attempt.AgentID == nil || session.AgentID != *attempt.AgentID {
				return wire.TaskStatePayload{}, fmt.Errorf("session %s does not belong to attempt %s", session.ID, attempt.ID)
			}
			wireSession := *session
			wireSession.CWD = ""
			wireSession.PID = 0
			snapshot.Session = &wireSession
		}
	}
	if value.ResultBundleID != nil {
		bundle, resultErr := repos.Results.Get(ctx, *value.ResultBundleID)
		if resultErr != nil {
			return wire.TaskStatePayload{}, fmt.Errorf("load result %s for task %s snapshot: %w", *value.ResultBundleID, taskID, resultErr)
		}
		if value.CurrentAttemptID == nil || bundle.AttemptID != *value.CurrentAttemptID {
			return wire.TaskStatePayload{}, fmt.Errorf("result %s does not belong to task %s attempt", bundle.ID, taskID)
		}
		snapshot.Result = &bundle
	}
	return snapshot, nil
}

func validateTaskSnapshot(envelope wire.Envelope, payload wire.TaskStatePayload) error {
	remote := payload.Task
	if remote == nil || remote.ID == "" || string(remote.ID) != envelope.AggregateID {
		return fmt.Errorf("task snapshot task does not match aggregate %s", envelope.AggregateID)
	}
	if envelope.AggregateRevision == 0 || remote.Revision != envelope.AggregateRevision {
		return fmt.Errorf("task snapshot revision does not match envelope")
	}
	if payload.Context == nil || payload.Context.ID == "" || payload.Context.ID != remote.ContextBundleID {
		return fmt.Errorf("task snapshot context does not match task %s", remote.ID)
	}
	if payload.Event == nil || payload.Event.ID == "" || payload.Event.TaskID != remote.ID || payload.Event.TraceID != remote.TraceID || payload.Event.Revision != remote.Revision {
		return fmt.Errorf("task snapshot event does not match task %s revision %d", remote.ID, remote.Revision)
	}
	if remote.CurrentAttemptID == nil {
		if payload.Attempt != nil || payload.Session != nil {
			return fmt.Errorf("task snapshot contains execution state without an attempt")
		}
	} else {
		if payload.Attempt == nil || payload.Attempt.ID != *remote.CurrentAttemptID || payload.Attempt.TaskID != remote.ID {
			return fmt.Errorf("task snapshot attempt does not match task %s", remote.ID)
		}
		if payload.Attempt.LocalWorkingDir != "" {
			return fmt.Errorf("task snapshot contains a local working directory")
		}
		if remote.AssignmentMode == nil || *remote.AssignmentMode != payload.Attempt.Mode {
			return fmt.Errorf("task snapshot assignment mode does not match task %s", remote.ID)
		}
		if !sameOptionalAgentID(remote.AssignedAgentID, payload.Attempt.AgentID) {
			return fmt.Errorf("task snapshot assigned Agent does not match task %s", remote.ID)
		}
		if payload.Attempt.SessionID == nil {
			if payload.Session != nil {
				return fmt.Errorf("task snapshot contains a session without an attempt session")
			}
		} else if payload.Session == nil || payload.Session.ID != *payload.Attempt.SessionID || payload.Session.AgentID == "" || !sameOptionalAgentID(payload.Attempt.AgentID, &payload.Session.AgentID) || payload.Session.CWD != "" || payload.Session.PID != 0 {
			return fmt.Errorf("task snapshot session does not match task %s", remote.ID)
		}
	}
	if remote.ResultBundleID == nil {
		if payload.Result != nil {
			return fmt.Errorf("task snapshot contains a result without a task result id")
		}
	} else if payload.Result == nil || payload.Result.ID != *remote.ResultBundleID || payload.Attempt == nil || payload.Result.AttemptID != payload.Attempt.ID {
		return fmt.Errorf("task snapshot result does not match task %s", remote.ID)
	}
	return nil
}

func validateInboundResultState(remote *task.Task, payload wire.TaskStatePayload) error {
	if remote.ResultBundleID == nil {
		if payload.Result != nil {
			return fmt.Errorf("task state contains a result without a task result id")
		}
		if remote.Status == task.StatusCompleted {
			return fmt.Errorf("completed task %s has no result bundle", remote.ID)
		}
		return nil
	}
	if payload.Result == nil || payload.Result.ID != *remote.ResultBundleID || remote.CurrentAttemptID == nil || payload.Result.AttemptID != *remote.CurrentAttemptID {
		return fmt.Errorf("task result does not match task %s", remote.ID)
	}
	return nil
}

func sameOptionalAgentID(left *identity.AgentID, right *identity.AgentID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func ensureInboundContext(ctx context.Context, repos Repositories, incoming contextbundle.Bundle) error {
	sanitized, err := sanitizeWireContext(incoming)
	if err != nil {
		return fmt.Errorf("sanitize context %s: %w", incoming.ID, err)
	}
	existing, err := repos.Contexts.Get(ctx, sanitized.ID)
	if errors.Is(err, ErrNotFound) {
		if insertErr := repos.Contexts.Insert(ctx, sanitized); insertErr != nil {
			return fmt.Errorf("insert context %s: %w", sanitized.ID, insertErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("load context %s: %w", sanitized.ID, err)
	}
	existingSanitized, sanitizeErr := sanitizeWireContext(existing)
	if sanitizeErr != nil {
		return fmt.Errorf("sanitize existing context %s: %w", sanitized.ID, sanitizeErr)
	}
	equal, compareErr := contextValuesEqual(existingSanitized, sanitized)
	if compareErr != nil {
		return fmt.Errorf("compare context %s: %w", sanitized.ID, compareErr)
	}
	if !equal {
		return fmt.Errorf("context %s conflicts with the existing durable context", sanitized.ID)
	}
	return nil
}

func ensureInboundAttempt(ctx context.Context, repos Repositories, incoming *task.Attempt) error {
	existing, err := repos.Attempts.Get(ctx, incoming.ID)
	if errors.Is(err, ErrNotFound) {
		value := *incoming
		value.LocalWorkingDir = ""
		if insertErr := repos.Attempts.Insert(ctx, &value); insertErr != nil {
			return fmt.Errorf("insert attempt %s: %w", incoming.ID, insertErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("load attempt %s: %w", incoming.ID, err)
	}
	if existing.TaskID != incoming.TaskID || existing.Number != incoming.Number || existing.Mode != incoming.Mode || !sameOptionalAgentID(existing.AgentID, incoming.AgentID) || existing.CreatedAt != incoming.CreatedAt {
		return fmt.Errorf("attempt %s conflicts with the existing durable attempt", incoming.ID)
	}
	value := *incoming
	value.LocalWorkingDir = existing.LocalWorkingDir
	if updateErr := repos.Attempts.Update(ctx, &value); updateErr != nil {
		return fmt.Errorf("update attempt %s: %w", incoming.ID, updateErr)
	}
	return nil
}

func ensureInboundSession(ctx context.Context, repos Repositories, incoming *agent.Session) error {
	existing, err := repos.Sessions.Get(ctx, incoming.ID)
	if errors.Is(err, ErrNotFound) {
		value := *incoming
		value.CWD = ""
		value.PID = 0
		if insertErr := repos.Sessions.Insert(ctx, &value); insertErr != nil {
			return fmt.Errorf("insert session %s: %w", incoming.ID, insertErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("load session %s: %w", incoming.ID, err)
	}
	if existing.AgentID != incoming.AgentID || existing.StartedAt != incoming.StartedAt {
		return fmt.Errorf("session %s conflicts with the existing durable session", incoming.ID)
	}
	value := *incoming
	value.CWD = existing.CWD
	value.PID = existing.PID
	if updateErr := repos.Sessions.Update(ctx, &value); updateErr != nil {
		return fmt.Errorf("update session %s: %w", incoming.ID, updateErr)
	}
	return nil
}

func ensureInboundResult(ctx context.Context, repos Repositories, incoming result.Bundle, taskID identity.TaskID) error {
	seen := make(map[identity.ArtifactID]struct{})
	for _, item := range incoming.Items {
		if item.ArtifactID == nil {
			if item.Kind == result.KindArtifact {
				return fmt.Errorf("result item %s is an artifact without an artifact id", item.ID)
			}
			continue
		}
		if item.Kind != result.KindArtifact || *item.ArtifactID == "" {
			return fmt.Errorf("result item %s has an invalid artifact reference", item.ID)
		}
		if _, exists := seen[*item.ArtifactID]; exists {
			continue
		}
		seen[*item.ArtifactID] = struct{}{}
		value, artifactErr := repos.Artifacts.Get(ctx, *item.ArtifactID)
		if errors.Is(artifactErr, ErrNotFound) {
			return fmt.Errorf("result artifact %s has not been received yet", *item.ArtifactID)
		}
		if artifactErr != nil {
			return fmt.Errorf("load result artifact %s: %w", *item.ArtifactID, artifactErr)
		}
		if value.TaskID == nil || *value.TaskID != taskID {
			return fmt.Errorf("result artifact %s does not belong to task %s", *item.ArtifactID, taskID)
		}
		if value.Status != artifact.StatusReady {
			return fmt.Errorf("result artifact %s is not ready", *item.ArtifactID)
		}
	}
	existing, err := repos.Results.Get(ctx, incoming.ID)
	if errors.Is(err, ErrNotFound) {
		if insertErr := repos.Results.Insert(ctx, incoming); insertErr != nil {
			return fmt.Errorf("insert result %s: %w", incoming.ID, insertErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("load result %s: %w", incoming.ID, err)
	}
	equal, compareErr := resultValuesEqual(existing, incoming)
	if compareErr != nil {
		return fmt.Errorf("compare result %s: %w", incoming.ID, compareErr)
	}
	if !equal {
		return fmt.Errorf("result %s conflicts with the existing durable result", incoming.ID)
	}
	return nil
}

func jsonValuesEqual(left, right any) (bool, error) {
	leftJSON, leftErr := json.Marshal(left)
	if leftErr != nil {
		return false, fmt.Errorf("marshal left value: %w", leftErr)
	}
	rightJSON, rightErr := json.Marshal(right)
	if rightErr != nil {
		return false, fmt.Errorf("marshal right value: %w", rightErr)
	}
	return bytes.Equal(leftJSON, rightJSON), nil
}

func contextValuesEqual(left, right contextbundle.Bundle) (bool, error) {
	left.Items = append([]contextbundle.Item{}, left.Items...)
	right.Items = append([]contextbundle.Item{}, right.Items...)
	return jsonValuesEqual(left, right)
}

func resultValuesEqual(left, right result.Bundle) (bool, error) {
	left.Items = append([]result.Item{}, left.Items...)
	right.Items = append([]result.Item{}, right.Items...)
	return jsonValuesEqual(left, right)
}
