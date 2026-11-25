package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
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
	source, err := s.repo.OpenArtifact(ctx, identity.ArtifactID(input.ArtifactID), personID)
	if err != nil {
		return MCPResultFile{}, err
	}
	defer source.Content.Close()
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return MCPResultFile{}, err
	}
	cache := filepath.Join(settings.Storage.FileDirectory, "mcp-results")
	if !filepath.IsAbs(cache) {
		return MCPResultFile{}, fmt.Errorf("Hub result cache requires an absolute file directory")
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return MCPResultFile{}, err
	}
	info, err := os.Lstat(cache)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return MCPResultFile{}, ErrArtifactIntegrity
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return MCPResultFile{}, err
	}
	defer root.Close()
	// The export name never includes model or remote filenames.
	name := uuid.NewString()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return MCPResultFile{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = root.Remove(name)
		}
	}()
	digest := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(file, digest), source.Content)
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil {
		return MCPResultFile{}, copyErr
	}
	if syncErr != nil {
		return MCPResultFile{}, syncErr
	}
	if closeErr != nil {
		return MCPResultFile{}, closeErr
	}
	if size != source.SizeBytes || hex.EncodeToString(digest.Sum(nil)) != source.SHA256 {
		return MCPResultFile{}, ErrArtifactIntegrity
	}
	keep = true
	return MCPResultFile{Path: filepath.Join(cache, name), Name: source.Name, MIMEType: source.MIMEType, SizeBytes: size, SHA256: source.SHA256}, nil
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
	if caller.ClientKind != "codex" || caller.ThreadID == "" {
		return MCPResultAck{}, ErrForbidden
	}
	if err := s.tasks.tx.Repositories().Returns.Acknowledge(ctx, identity.TaskID(input.TaskID), input.TerminalRevision, caller.ThreadID, input.NotificationID); err != nil {
		return MCPResultAck{}, err
	}
	return MCPResultAck{TaskID: input.TaskID, TerminalRevision: input.TerminalRevision, NotificationID: input.NotificationID, State: "retrieved"}, nil
}
