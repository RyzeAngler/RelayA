package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

const taskSummarySelect = `SELECT t.id, t.title,
	op.id, op.display_name, op.avatar_uri,
	rp.id, rp.display_name, rp.avatar_uri,
	t.created_at, t.received_at, t.updated_at, t.status, t.revision
	FROM tasks t
	JOIN persons op ON op.id=t.origin_person_id
	JOIN persons rp ON rp.id=t.target_person_id`

func (s *Store) ListTaskViews(ctx context.Context, personID identity.PersonID, filter application.TaskListFilter) (application.TaskPage, error) {
	column := "t.target_person_id"
	if filter.Mailbox == "sent" {
		column = "t.origin_person_id"
	}
	conditions := []string{column + " = ?"}
	args := []any{string(personID)}
	if len(filter.StatusGroups) > 0 {
		placeholders := make([]string, 0, len(filter.StatusGroups))
		for _, group := range filter.StatusGroups {
			placeholders = append(placeholders, "?")
			args = append(args, group)
		}
		conditions = append(conditions, taskStatusGroupSQL("t.status")+" IN ("+strings.Join(placeholders, ",")+")")
	}
	where := strings.Join(conditions, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks t WHERE `+where, args...).Scan(&total); err != nil {
		return application.TaskPage{}, err
	}
	order := taskOrder(filter.Sort, filter.Mailbox)
	queryArgs := append(append([]any(nil), args...), filter.PageSize, (filter.Page-1)*filter.PageSize)
	rows, err := s.db.QueryContext(ctx, taskSummarySelect+` WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return application.TaskPage{}, err
	}
	defer rows.Close()
	items, err := scanTaskSummaries(rows)
	if err != nil {
		return application.TaskPage{}, err
	}
	return application.TaskPage{Items: items, Pagination: application.NewPagination(filter.Page, filter.PageSize, total)}, nil
}

func scanTaskSummaries(rows *sql.Rows) ([]application.TaskSummary, error) {
	items := make([]application.TaskSummary, 0)
	for rows.Next() {
		var value application.TaskSummary
		var senderAvatar, recipientAvatar string
		var created, updated string
		var received sql.NullString
		if err := rows.Scan(&value.TaskID, &value.Title,
			&value.Sender.PersonID, &value.Sender.DisplayName, &senderAvatar,
			&value.Recipient.PersonID, &value.Recipient.DisplayName, &recipientAvatar,
			&created, &received, &updated, &value.Status, &value.Revision); err != nil {
			return nil, err
		}
		value.Sender.AvatarURL = application.FormatMediaURL(senderAvatar)
		value.Recipient.AvatarURL = application.FormatMediaURL(recipientAvatar)
		value.CreatedAt = parseTime(created)
		value.ReceivedAt = parseNullableTime(received)
		value.UpdatedAt = parseTime(updated)
		value.StatusGroup = application.TaskStatusGroup(task.Status(value.Status))
		items = append(items, value)
	}
	return items, rows.Err()
}

func taskStatusGroupSQL(column string) string {
	return `CASE WHEN ` + column + ` IN ('queued','pending_acceptance') THEN 'pending' WHEN ` + column + ` IN ('accepted','starting','running') THEN 'running' WHEN ` + column + `='completed' THEN 'completed' WHEN ` + column + `='rejected' THEN 'rejected' WHEN ` + column + `='failed' THEN 'failed' WHEN ` + column + `='cancelled' THEN 'cancelled' ELSE 'failed' END`
}

func taskOrder(value, mailbox string) string {
	allowed := map[string]string{"created_at": "t.created_at ASC", "-created_at": "t.created_at DESC", "received_at": "t.received_at ASC", "-received_at": "t.received_at DESC", "updated_at": "t.updated_at ASC", "-updated_at": "t.updated_at DESC"}
	if order, ok := allowed[value]; ok {
		return order
	}
	if mailbox == "inbox" {
		return "t.received_at DESC, t.created_at DESC"
	}
	return "t.created_at DESC"
}

func (s *Store) GetTaskDetail(ctx context.Context, taskID identity.TaskID, personID identity.PersonID, includeEligible bool) (application.TaskDetailView, error) {
	value, err := s.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return application.TaskDetailView{}, application.ErrNotFound
		}
		return application.TaskDetailView{}, err
	}
	if value.OriginPersonID != personID && value.TargetPersonID != personID {
		return application.TaskDetailView{}, application.ErrForbidden
	}
	sender, err := s.personRef(ctx, value.OriginPersonID)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	recipient, err := s.personRef(ctx, value.TargetPersonID)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	bundle, err := s.Repositories().Contexts.Get(ctx, value.ContextBundleID)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	assigned := optionalString(value.AssignedAgentID)
	files, err := inputFiles(bundle)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	detail := application.TaskDetailView{
		TaskID: string(value.ID), Payload: application.TaskPayloadView{Title: value.Title, Description: value.Description, ExpectedResult: value.ExpectedOutput, InputFiles: files, ContextItems: contextItems(bundle)},
		Sender: sender, Recipient: recipient, CreatedAt: value.CreatedAt, ReceivedAt: value.ReceivedAt, UpdatedAt: value.UpdatedAt,
		Status: string(value.Status), StatusGroup: application.TaskStatusGroup(value.Status), AssignedAgentID: assigned,
		AcceptedAt: value.AcceptedAt, CancelRequestedAt: value.CancelRequestedAt, Revision: value.Revision,
	}
	if value.ResultBundleID != nil {
		storedResult, resultErr := s.Repositories().Results.Get(ctx, *value.ResultBundleID)
		if resultErr != nil {
			return application.TaskDetailView{}, fmt.Errorf("load task result: %w", resultErr)
		}
		outcome := &application.TaskOutcomeView{
			Status: string(value.Status), Summary: storedResult.Summary,
			StartedAt: value.StartedAt, CompletedAt: value.CompletedAt,
			Items:     make([]application.ResultItemView, 0, len(storedResult.Items)),
			Artifacts: make([]application.ResultArtifact, 0),
		}
		seenArtifacts := make(map[identity.ArtifactID]struct{})
		for _, item := range storedResult.Items {
			itemView := application.ResultItemView{ID: item.ID, Ordinal: item.Ordinal, Kind: string(item.Kind), Title: item.Title, Content: item.Content, ArtifactID: optionalString(item.ArtifactID)}
			outcome.Items = append(outcome.Items, itemView)
			if item.ArtifactID == nil {
				continue
			}
			if _, seen := seenArtifacts[*item.ArtifactID]; seen {
				continue
			}
			seenArtifacts[*item.ArtifactID] = struct{}{}
			storedArtifact, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
			if artifactErr != nil {
				return application.TaskDetailView{}, fmt.Errorf("load result artifact %s: %w", *item.ArtifactID, artifactErr)
			}
			outcome.Artifacts = append(outcome.Artifacts, application.ResultArtifact{ArtifactID: string(storedArtifact.ID), Name: storedArtifact.Name, MIMEType: storedArtifact.MIMEType, SizeBytes: storedArtifact.SizeBytes, Availability: string(storedArtifact.Status)})
		}
		detail.Outcome = outcome
	}
	if value.Status == task.StatusFailed {
		detail.Outcome = &application.TaskOutcomeView{Status: string(value.Status), Failure: &application.FailureView{Code: value.FailureCode, Message: value.FailureMessage}, StartedAt: value.StartedAt, CompletedAt: value.CompletedAt}
	}
	fileIndex := 0
	for _, item := range bundle.Items {
		if item.Kind != contextbundle.KindFileReference && item.Kind != contextbundle.KindArtifact {
			continue
		}
		if item.ArtifactID != nil {
			stored, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
			if artifactErr != nil {
				if errors.Is(artifactErr, application.ErrNotFound) {
					detail.Payload.InputFiles[fileIndex].Availability = "missing"
				} else {
					return application.TaskDetailView{}, fmt.Errorf("load input artifact %s: %w", *item.ArtifactID, artifactErr)
				}
			} else {
				detail.Payload.InputFiles[fileIndex].Availability = string(stored.Status)
			}
		}
		fileIndex++
	}
	detail.Permissions.CanAccept = value.TargetPersonID == personID && value.Status == task.StatusPendingAcceptance
	detail.Permissions.CanReject = detail.Permissions.CanAccept
	detail.Permissions.CanExecute = value.TargetPersonID == personID && value.Status == task.StatusAccepted && value.CurrentAttemptID == nil
	if includeEligible && (detail.Permissions.CanAccept || detail.Permissions.CanExecute) {
		_, deviceID, _, err := s.GetLocalProfile(ctx)
		if err != nil {
			return application.TaskDetailView{}, err
		}
		detail.EligibleAgents, err = s.ListLocalAgents(ctx, deviceID, "", true)
		if err != nil {
			return application.TaskDetailView{}, err
		}
		for index := range detail.EligibleAgents {
			agentValue := &detail.EligibleAgents[index]
			agentValue.Selectable = agentValue.Status == "online" && agentValue.Availability == "idle" && agentValue.Capabilities != nil && agentValue.Capabilities.Start
			if !agentValue.Selectable {
				reason := agentValue.Availability
				if agentValue.Status != "online" {
					reason = "offline"
				} else if agentValue.Capabilities == nil || !agentValue.Capabilities.Start {
					reason = "start_unsupported"
				}
				agentValue.UnavailableReason = &reason
			}
		}
	}
	return detail, nil
}

func contextItems(bundle contextbundle.Bundle) []application.TaskContextItemView {
	items := make([]application.TaskContextItemView, 0, len(bundle.Items))
	for _, item := range bundle.Items {
		view := application.TaskContextItemView{Kind: string(item.Kind), Title: item.Title, Text: item.Text, URI: item.URI}
		if item.Kind == contextbundle.KindFileReference || item.Kind == contextbundle.KindArtifact {
			view.Text = ""
			view.URI = ""
		}
		items = append(items, view)
	}
	return items
}

func inputFiles(bundle contextbundle.Bundle) ([]application.TaskInputFileView, error) {
	items := make([]application.TaskInputFileView, 0)
	for _, item := range bundle.Items {
		if item.Kind != contextbundle.KindFileReference && item.Kind != contextbundle.KindArtifact {
			continue
		}
		metadata := struct {
			FileID       string `json:"file_id"`
			Name         string `json:"name"`
			MIMEType     string `json:"mime_type"`
			SizeBytes    int64  `json:"size_bytes"`
			Availability string `json:"availability"`
		}{}
		if len(item.MetadataJSON) > 0 {
			if err := json.Unmarshal(item.MetadataJSON, &metadata); err != nil {
				return nil, fmt.Errorf("decode input file metadata %q: %w", item.Title, err)
			}
		}
		if metadata.FileID == "" {
			metadata.FileID = item.ID
			if item.ArtifactID != nil {
				metadata.FileID = string(*item.ArtifactID)
			}
		}
		if metadata.Name == "" {
			metadata.Name = item.Title
		}
		if metadata.MIMEType == "" {
			metadata.MIMEType = "application/octet-stream"
		}
		if metadata.Availability == "" {
			metadata.Availability = "missing"
		}
		items = append(items, application.TaskInputFileView{FileID: metadata.FileID, Name: metadata.Name, MIMEType: metadata.MIMEType, SizeBytes: metadata.SizeBytes, Availability: metadata.Availability})
	}
	return items, nil
}

func (s *Store) TaskInputFilesReady(ctx context.Context, taskID identity.TaskID) (bool, error) {
	value, err := s.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return false, err
	}
	bundle, err := s.Repositories().Contexts.Get(ctx, value.ContextBundleID)
	if err != nil {
		return false, err
	}
	files, err := inputFiles(bundle)
	if err != nil {
		return false, err
	}
	for _, file := range files {
		if file.Availability != "ready" {
			return false, nil
		}
	}
	for _, item := range bundle.Items {
		if item.ArtifactID == nil {
			continue
		}
		stored, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
		if artifactErr != nil {
			if errors.Is(artifactErr, application.ErrNotFound) {
				return false, nil
			}
			return false, fmt.Errorf("load input artifact %s: %w", *item.ArtifactID, artifactErr)
		}
		if stored.Status != artifact.StatusReady {
			return false, nil
		}
	}
	return true, nil
}

func (s *Store) GetVisibleArtifact(ctx context.Context, artifactID identity.ArtifactID, personID identity.PersonID) (application.VisibleArtifact, error) {
	var value application.VisibleArtifact
	var status, updated string
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.name, a.mime_type, a.size_bytes, a.sha256, a.path, a.status, a.updated_at
		FROM artifacts a
		JOIN tasks t ON t.id = a.task_id
		WHERE a.id=? AND (t.origin_person_id=? OR t.target_person_id=?)
		  AND EXISTS (
			SELECT 1 FROM result_bundles rb
			JOIN result_items ri ON ri.bundle_id=rb.id
			WHERE rb.id=t.result_bundle_id AND ri.artifact_id=a.id
		  )`,
		string(artifactID), string(personID), string(personID)).Scan(
		&value.ID, &value.Name, &value.MIMEType, &value.SizeBytes, &value.SHA256, &value.Path, &status, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return application.VisibleArtifact{}, application.ErrNotFound
	}
	if err != nil {
		return application.VisibleArtifact{}, err
	}
	value.Status = artifact.Status(status)
	value.UpdatedAt = parseTime(updated)
	return value, nil
}
