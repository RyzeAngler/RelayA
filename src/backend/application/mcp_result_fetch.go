package application

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
)

// ResultFetch exports only an artifact declared in the requested visible result.
func (s *MCPService) ResultFetch(ctx context.Context, input MCPResultFetchInput) (MCPResultFile, error) {
	if strings.TrimSpace(input.TaskID) == "" || strings.TrimSpace(input.ArtifactID) == "" {
		return MCPResultFile{}, fmt.Errorf("task_id and artifact_id are required: %w", ErrInvalidArgument)
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return MCPResultFile{}, err
	}
	detail, err := s.repo.GetTaskDetail(ctx, identity.TaskID(input.TaskID), personID, false)
	if err != nil {
		return MCPResultFile{}, err
	}
	declared := false
	if detail.Outcome != nil {
		for _, item := range detail.Outcome.Artifacts {
			if item.ArtifactID == input.ArtifactID {
				declared = true
				break
			}
		}
	}
	if !declared {
		return MCPResultFile{}, ErrNotFound
	}
	meta, err := s.repo.GetVisibleArtifact(ctx, identity.ArtifactID(input.ArtifactID), personID)
	if err != nil {
		return MCPResultFile{}, err
	}
	if meta.Status != artifact.StatusReady {
		return MCPResultFile{}, ErrArtifactNotReady
	}
	content, err := s.files.OpenVerified(meta.Path, meta.SizeBytes, meta.SHA256)
	if err != nil {
		return MCPResultFile{}, err
	}
	defer content.Close()
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return MCPResultFile{}, err
	}
	cache := filepath.Join(settings.Storage.FileDirectory, "mcp-results")
	exportPath, size, err := s.files.ExportVerified(cache, content, meta.SizeBytes, meta.SHA256)
	if err != nil {
		return MCPResultFile{}, err
	}
	return MCPResultFile{Path: exportPath, Name: meta.Name, MIMEType: meta.MIMEType, SizeBytes: size, SHA256: meta.SHA256}, nil
}

// ResultAck is a separate call so generating a response cannot acknowledge lost output.
func (s *MCPService) ResultAck(ctx context.Context, input MCPResultAckInput) (MCPResultAck, error) {
	if strings.TrimSpace(input.TaskID) == "" || strings.TrimSpace(input.NotificationID) == "" || input.TerminalRevision == 0 {
		return MCPResultAck{}, fmt.Errorf("task_id, terminal_revision and notification_id are required: %w", ErrInvalidArgument)
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return MCPResultAck{}, err
	}
	if _, err := s.repo.GetTaskDetail(ctx, identity.TaskID(input.TaskID), personID, false); err != nil {
		return MCPResultAck{}, err
	}
	caller := localapi.CallerFromContext(ctx)
	if caller.ClientKind == "" || caller.ThreadID == "" {
		return MCPResultAck{}, ErrForbidden
	}
	if err := s.returns.Acknowledge(ctx, identity.TaskID(input.TaskID), input.TerminalRevision, caller.ClientKind, caller.ThreadID, input.NotificationID); err != nil {
		return MCPResultAck{}, err
	}
	return MCPResultAck{TaskID: input.TaskID, TerminalRevision: input.TerminalRevision, NotificationID: input.NotificationID, State: "retrieved"}, nil
}
