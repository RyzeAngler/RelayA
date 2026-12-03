package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

// ArtifactTransfer is the narrow file capability used by Hub wire delivery.
type ArtifactTransfer interface {
	EnqueueForTask(context.Context, identity.HubID, identity.TaskID, json.RawMessage) error
	ResultDeliveryReady(context.Context, identity.HubID, json.RawMessage) (bool, error)
	ApplyInbound(context.Context, wire.Envelope) (wire.Ack, error)
}

// ArtifactRegistrar is the local capability required by MCP task creation.
// Keeping registration separate from transfer prevents MCP from depending on
// the concrete ArtifactService implementation.
type ArtifactRegistrar interface {
	RegisterLocal(context.Context, string, string, string, *identity.TaskID) (*artifact.Artifact, error)
	DeleteLocal(context.Context, identity.ArtifactID) error
	DeleteLocalIfUnbound(context.Context, identity.ArtifactID) error
}

// ArtifactService owns metadata, local hashing, durable chunk outbox rows and
// the receiver-side atomic rename from .part to the verified final file.
type ArtifactService struct {
	tx            TransactionManager
	files         ArtifactFileStore
	fileDirectory string
	ownerPersonID identity.PersonID
	clock         Clock
}

func NewArtifactService(tx TransactionManager, files ArtifactFileStore, fileDirectory string, ownerPersonID identity.PersonID, clock Clock) (*ArtifactService, error) {
	if tx == nil || files == nil {
		return nil, errors.New("artifact service transaction manager and file store are required")
	}
	fileDirectory = strings.TrimSpace(fileDirectory)
	if fileDirectory == "" {
		return nil, errors.New("artifact service file directory is required")
	}
	if ownerPersonID == "" {
		return nil, errors.New("artifact service owner person is required")
	}
	absoluteDirectory, err := files.EnsureDir(fileDirectory)
	if err != nil {
		return nil, fmt.Errorf("prepare artifact file directory: %w", err)
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &ArtifactService{tx: tx, files: files, fileDirectory: absoluteDirectory, ownerPersonID: ownerPersonID, clock: clock}, nil
}

// RegisterLocal hashes a local regular file and records it for later task
// transfer. The original path stays local and is never put into a wire payload.
func (s *ArtifactService) RegisterLocal(ctx context.Context, path, name, mimeType string, taskID *identity.TaskID) (*artifact.Artifact, error) {
	info, err := s.files.InspectRegularFile(path)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = info.BaseName
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if err := validateArtifactMetadata(name, mimeType); err != nil {
		return nil, err
	}
	now := s.clock.Now()
	value := &artifact.Artifact{ID: identity.NewArtifactID(), OwnerPersonID: s.ownerPersonID, TaskID: taskID, Name: name, MIMEType: mimeType, SizeBytes: info.SizeBytes, SHA256: info.SHA256, Path: info.AbsolutePath, Status: artifact.StatusReady, CreatedAt: now, UpdatedAt: now}
	if err := s.tx.Repositories().Artifacts.Insert(ctx, value); err != nil {
		return nil, err
	}
	return value, nil
}

// DeleteLocal removes an unbound locally registered Artifact row after a task
// creation transaction fails. The source file is user-owned and is never
// deleted by Suxuan.
func (s *ArtifactService) DeleteLocal(ctx context.Context, artifactID identity.ArtifactID) error {
	if artifactID == "" {
		return errors.New("artifact id is required")
	}
	value, err := s.tx.Repositories().Artifacts.Get(ctx, artifactID)
	if err != nil {
		return err
	}
	if value.OwnerPersonID != s.ownerPersonID || value.TaskID != nil {
		return fmt.Errorf("artifact %s is not an unbound local artifact", artifactID)
	}
	return s.tx.Repositories().Artifacts.Delete(ctx, artifactID)
}

// DeleteLocalIfUnbound removes a locally registered artifact only if it is
// still unbound to any task, such as after a concurrent idempotent retry wins.
func (s *ArtifactService) DeleteLocalIfUnbound(ctx context.Context, artifactID identity.ArtifactID) error {
	if artifactID == "" {
		return errors.New("artifact id is required")
	}
	value, err := s.tx.Repositories().Artifacts.Get(ctx, artifactID)
	if err != nil {
		return err
	}
	if value.TaskID != nil {
		return nil
	}
	if value.OwnerPersonID != s.ownerPersonID {
		return fmt.Errorf("artifact %s is not an unbound local artifact", artifactID)
	}
	return s.tx.Repositories().Artifacts.Delete(ctx, artifactID)
}

// EnqueueForTask creates an offer, durable chunks, and a completion message
// for every input or result Artifact referenced by a task state payload. Every
// referenced Artifact must already exist and be ready before its state can be
// delivered.
func (s *ArtifactService) EnqueueForTask(ctx context.Context, peerHubID identity.HubID, taskID identity.TaskID, raw json.RawMessage) error {
	var payload wire.TaskStatePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("decode task context for artifacts: %w", err)
	}
	if payload.Context != nil {
		for _, item := range payload.Context.Items {
			if item.ArtifactID == nil {
				continue
			}
			if err := s.enqueueReferencedArtifact(ctx, peerHubID, taskID, *item.ArtifactID); err != nil {
				return err
			}
		}
	}
	if payload.Result == nil {
		return nil
	}
	for _, item := range payload.Result.Items {
		if item.ArtifactID == nil {
			continue
		}
		if item.Kind != result.KindArtifact {
			return fmt.Errorf("result item %s references an artifact without artifact kind", item.ID)
		}
		if err := s.enqueueReferencedArtifact(ctx, peerHubID, taskID, *item.ArtifactID); err != nil {
			return err
		}
	}
	return nil
}

// ResultDeliveryReady reports whether every result Artifact has received a
// durable file.complete acknowledgement from the target Hub. A task.result
// message must remain pending until this becomes true.
func (s *ArtifactService) ResultDeliveryReady(ctx context.Context, peerHubID identity.HubID, raw json.RawMessage) (bool, error) {
	var payload wire.TaskStatePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return false, fmt.Errorf("decode task result for artifact readiness: %w", err)
	}
	if payload.Result == nil {
		return true, nil
	}
	seen := make(map[identity.ArtifactID]struct{})
	for _, item := range payload.Result.Items {
		if item.ArtifactID == nil {
			continue
		}
		if item.Kind != result.KindArtifact {
			return false, fmt.Errorf("result item %s references an artifact without artifact kind", item.ID)
		}
		if _, exists := seen[*item.ArtifactID]; exists {
			continue
		}
		seen[*item.ArtifactID] = struct{}{}
		messages, err := s.tx.Repositories().Wire.ListByAggregate(ctx, string(*item.ArtifactID))
		if err != nil {
			return false, fmt.Errorf("list result artifact %s delivery: %w", *item.ArtifactID, err)
		}
		completeFound := false
		completeAcknowledged := false
		for _, message := range messages {
			if message.PeerHubID != peerHubID || message.Type != string(hubprotocol.MessageFileComplete) {
				continue
			}
			completeFound = true
			switch message.Status {
			case wire.StatusAcknowledged:
				completeAcknowledged = true
			case wire.StatusFailed:
				return false, fmt.Errorf("result artifact %s delivery failed", *item.ArtifactID)
			}
		}
		if !completeFound || !completeAcknowledged {
			return false, nil
		}
	}
	return true, nil
}

func (s *ArtifactService) enqueueReferencedArtifact(ctx context.Context, peerHubID identity.HubID, taskID identity.TaskID, artifactID identity.ArtifactID) error {
	value, err := s.tx.Repositories().Artifacts.Get(ctx, artifactID)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("artifact %s is not registered: %w", artifactID, ErrNotFound)
	}
	if err != nil {
		return err
	}
	if value.Status != artifact.StatusReady {
		return fmt.Errorf("artifact %s is not ready", value.ID)
	}
	if err := s.enqueueArtifact(ctx, peerHubID, taskID, value); err != nil {
		return err
	}
	return nil
}

func (s *ArtifactService) enqueueArtifact(ctx context.Context, peerHubID identity.HubID, taskID identity.TaskID, value *artifact.Artifact) error {
	existingMessages, err := s.tx.Repositories().Wire.ListByAggregate(ctx, string(value.ID))
	if err != nil {
		return err
	}
	for _, existing := range existingMessages {
		if existing.PeerHubID == peerHubID && existing.Type == string(hubprotocol.MessageFileComplete) && existing.Status != wire.StatusFailed {
			return nil
		}
	}
	file, size, err := s.files.OpenForRead(value.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	if size != value.SizeBytes {
		return fmt.Errorf("artifact %s changed since registration", value.ID)
	}
	digest := sha256.New()
	total := int((value.SizeBytes + int64(wire.FileChunkSize) - 1) / int64(wire.FileChunkSize))
	offerPayload, err := json.Marshal(wire.FileOffer{ArtifactID: value.ID, TaskID: taskID, Name: value.Name, MIMEType: value.MIMEType, SizeBytes: value.SizeBytes, SHA256: value.SHA256, ChunkSize: wire.FileChunkSize, TotalChunks: total})
	if err != nil {
		return err
	}
	return s.tx.WithinTx(ctx, func(repos Repositories) error {
		if err := repos.Wire.Insert(ctx, wire.NewOutbound(peerHubID, string(hubprotocol.MessageFileOffer), string(value.ID), 0, offerPayload, s.clock.Now())); err != nil {
			return err
		}
		buffer := make([]byte, wire.FileChunkSize)
		for index := 0; ; index++ {
			read, readErr := io.ReadFull(file, buffer)
			if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
				return readErr
			}
			if read == 0 {
				break
			}
			if _, err := digest.Write(buffer[:read]); err != nil {
				return err
			}
			chunkPayload, marshalErr := json.Marshal(wire.FileChunk{ArtifactID: value.ID, TaskID: taskID, Index: index, Offset: int64(index * wire.FileChunkSize), Data: append([]byte(nil), buffer[:read]...)})
			if marshalErr != nil {
				return marshalErr
			}
			if insertErr := repos.Wire.Insert(ctx, wire.NewOutbound(peerHubID, string(hubprotocol.MessageFileChunk), string(value.ID), uint64(index), chunkPayload, s.clock.Now())); insertErr != nil {
				return insertErr
			}
			if readErr == io.ErrUnexpectedEOF {
				break
			}
		}
		if hex.EncodeToString(digest.Sum(nil)) != value.SHA256 {
			return fmt.Errorf("artifact %s changed since registration", value.ID)
		}
		completePayload, marshalErr := json.Marshal(wire.FileComplete{ArtifactID: value.ID, TaskID: taskID, SizeBytes: value.SizeBytes, SHA256: value.SHA256})
		if marshalErr != nil {
			return marshalErr
		}
		return repos.Wire.Insert(ctx, wire.NewOutbound(peerHubID, string(hubprotocol.MessageFileComplete), string(value.ID), uint64(total), completePayload, s.clock.Now()))
	})
}

// ApplyInbound persists an offer, writes chunks at their declared offsets,
// and atomically promotes a verified .part file. Each envelope is idempotent
// because writing a chunk at the same offset is safe on retries.
func (s *ArtifactService) ApplyInbound(ctx context.Context, envelope wire.Envelope) (wire.Ack, error) {
	switch hubprotocol.MessageType(envelope.Type) {
	case hubprotocol.MessageFileOffer:
		return s.applyOffer(ctx, envelope)
	case hubprotocol.MessageFileChunk:
		return s.applyChunk(ctx, envelope)
	case hubprotocol.MessageFileComplete:
		return s.applyComplete(ctx, envelope)
	default:
		return wire.Ack{}, fmt.Errorf("unsupported file message type %q", envelope.Type)
	}
}

func (s *ArtifactService) applyOffer(ctx context.Context, envelope wire.Envelope) (wire.Ack, error) {
	var offer wire.FileOffer
	if err := json.Unmarshal(envelope.Payload, &offer); err != nil {
		return fileFailed(envelope, "INVALID_FILE_OFFER", err.Error()), nil
	}
	if err := validateOffer(envelope, offer); err != nil {
		return fileFailed(envelope, "INVALID_FILE_OFFER", err.Error()), nil
	}
	expectedChunks := int((offer.SizeBytes + int64(offer.ChunkSize) - 1) / int64(offer.ChunkSize))
	if offer.TotalChunks != expectedChunks {
		return fileFailed(envelope, "INVALID_FILE_OFFER", "total_chunks does not match size_bytes"), nil
	}
	now := s.clock.Now()
	path, err := s.localPath(offer.ArtifactID)
	if err != nil {
		return wire.Ack{}, err
	}
	value, getErr := s.tx.Repositories().Artifacts.Get(ctx, offer.ArtifactID)
	if errors.Is(getErr, ErrNotFound) {
		value = &artifact.Artifact{ID: offer.ArtifactID, OwnerPersonID: s.ownerPersonID, TaskID: &offer.TaskID, Name: offer.Name, MIMEType: offer.MIMEType, SizeBytes: offer.SizeBytes, SHA256: offer.SHA256, Path: path, Status: artifact.StatusReceiving, CreatedAt: now, UpdatedAt: now}
		if err := s.tx.Repositories().Artifacts.Insert(ctx, value); err != nil {
			return wire.Ack{}, err
		}
	} else if getErr != nil {
		return wire.Ack{}, getErr
	} else {
		if value.SizeBytes != offer.SizeBytes || value.SHA256 != offer.SHA256 {
			return fileFailed(envelope, "FILE_METADATA_CONFLICT", "artifact metadata differs from existing offer"), nil
		}
		if value.OwnerPersonID != s.ownerPersonID || value.TaskID == nil || *value.TaskID != offer.TaskID {
			return fileFailed(envelope, "FILE_TASK_MISMATCH", "offer task does not match the existing artifact"), nil
		}
		if value.Status == artifact.StatusReady {
			if valid, verifyErr := s.files.VerifyFile(value.Path, value.SizeBytes, value.SHA256); verifyErr == nil && valid {
				return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision}, nil
			}
		}
		value.Status = artifact.StatusReceiving
		value.UpdatedAt = now
		if err := s.tx.Repositories().Artifacts.Update(ctx, value); err != nil {
			return wire.Ack{}, err
		}
	}
	if err := s.files.PreparePart(path+".part", offer.SizeBytes); err != nil {
		return wire.Ack{}, err
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision}, nil
}

func (s *ArtifactService) applyChunk(ctx context.Context, envelope wire.Envelope) (wire.Ack, error) {
	var chunk wire.FileChunk
	if err := json.Unmarshal(envelope.Payload, &chunk); err != nil {
		return fileFailed(envelope, "INVALID_FILE_CHUNK", err.Error()), nil
	}
	if chunk.ArtifactID == "" || envelope.AggregateID != string(chunk.ArtifactID) || chunk.Index < 0 || chunk.Offset < 0 {
		return fileFailed(envelope, "INVALID_FILE_CHUNK", "chunk identity is invalid"), nil
	}
	value, err := s.tx.Repositories().Artifacts.Get(ctx, chunk.ArtifactID)
	if err != nil {
		return wire.Ack{}, err
	}
	totalChunks := int((value.SizeBytes + int64(wire.FileChunkSize) - 1) / int64(wire.FileChunkSize))
	if value.OwnerPersonID != s.ownerPersonID || value.TaskID == nil || *value.TaskID != chunk.TaskID {
		return fileFailed(envelope, "FILE_TASK_MISMATCH", "chunk task does not match the offered artifact"), nil
	}
	if value.Status == artifact.StatusReady {
		return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision}, nil
	}
	if value.Status != artifact.StatusReceiving || chunk.Index >= totalChunks || chunk.Offset != int64(chunk.Index)*int64(wire.FileChunkSize) || chunk.Offset+int64(len(chunk.Data)) > value.SizeBytes || len(chunk.Data) > wire.FileChunkSize || chunk.Index != int(chunk.Offset/int64(wire.FileChunkSize)) {
		return fileFailed(envelope, "FILE_CHUNK_OUT_OF_RANGE", "chunk does not fit the offered artifact"), nil
	}
	if err := s.files.WritePartAt(value.Path+".part", chunk.Data, chunk.Offset); err != nil {
		return wire.Ack{}, err
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision}, nil
}

func (s *ArtifactService) applyComplete(ctx context.Context, envelope wire.Envelope) (wire.Ack, error) {
	var complete wire.FileComplete
	if err := json.Unmarshal(envelope.Payload, &complete); err != nil {
		return fileFailed(envelope, "INVALID_FILE_COMPLETE", err.Error()), nil
	}
	if complete.ArtifactID == "" || envelope.AggregateID != string(complete.ArtifactID) {
		return fileFailed(envelope, "INVALID_FILE_COMPLETE", "completion identity is invalid"), nil
	}
	value, err := s.tx.Repositories().Artifacts.Get(ctx, complete.ArtifactID)
	if err != nil {
		return wire.Ack{}, err
	}
	if value.SizeBytes != complete.SizeBytes || value.SHA256 != complete.SHA256 {
		return fileFailed(envelope, "FILE_METADATA_CONFLICT", "completion metadata differs from offer"), nil
	}
	if value.OwnerPersonID != s.ownerPersonID || value.TaskID == nil || complete.TaskID != *value.TaskID {
		return fileFailed(envelope, "FILE_TASK_MISMATCH", "completion task does not match the offer"), nil
	}
	if valid, verifyErr := s.files.VerifyFile(value.Path, value.SizeBytes, value.SHA256); verifyErr == nil && valid {
		if value.Status != artifact.StatusReady {
			value.Status = artifact.StatusReady
			value.UpdatedAt = s.clock.Now()
			if err := s.tx.Repositories().Artifacts.Update(ctx, value); err != nil {
				return wire.Ack{}, fmt.Errorf("recover ready artifact state: %w", err)
			}
		}
		return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision}, nil
	}
	outcome, err := s.files.PromotePart(value.Path+".part", value.Path, value.SizeBytes, value.SHA256)
	if err != nil {
		return wire.Ack{}, err
	}
	if outcome.IntegrityFailed {
		value.Status = artifact.StatusFailed
		value.UpdatedAt = s.clock.Now()
		if err := s.tx.Repositories().Artifacts.Update(ctx, value); err != nil {
			return wire.Ack{}, fmt.Errorf("persist failed artifact state: %w", err)
		}
		return fileFailed(envelope, "FILE_INTEGRITY_FAILED", "received file does not match SHA-256"), nil
	}
	if outcome.FinalConflict {
		return fileFailed(envelope, "FILE_FINAL_CONFLICT", "a different file already exists at the artifact destination"), nil
	}
	value.Status = artifact.StatusReady
	value.UpdatedAt = s.clock.Now()
	if err := s.tx.Repositories().Artifacts.Update(ctx, value); err != nil {
		return wire.Ack{}, err
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision}, nil
}

func (s *ArtifactService) localPath(id identity.ArtifactID) (string, error) {
	if id == "" || strings.ContainsAny(string(id), `/\\`) || strings.Contains(string(id), "..") {
		return "", errors.New("invalid artifact id")
	}
	if s.fileDirectory == "" {
		return "", errors.New("artifact file directory is required")
	}
	if _, err := s.files.EnsureDir(s.fileDirectory); err != nil {
		return "", err
	}
	return filepath.Join(s.fileDirectory, string(id)), nil
}

func validateOffer(envelope wire.Envelope, offer wire.FileOffer) error {
	if offer.ArtifactID == "" || offer.TaskID == "" || envelope.AggregateID != string(offer.ArtifactID) || offer.SizeBytes < 0 || offer.ChunkSize != wire.FileChunkSize || offer.TotalChunks < 0 || len(offer.SHA256) != sha256.Size*2 {
		return errors.New("invalid file offer fields")
	}
	if _, err := hex.DecodeString(offer.SHA256); err != nil {
		return fmt.Errorf("invalid file offer sha-256: %w", err)
	}
	if err := validateArtifactMetadata(offer.Name, offer.MIMEType); err != nil {
		return err
	}
	return nil
}

func validateArtifactMetadata(name, mimeType string) error {
	name = strings.TrimSpace(name)
	mimeType = strings.TrimSpace(mimeType)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("artifact name must be a single safe filename")
	}
	if mimeType == "" || strings.ContainsAny(mimeType, "\x00\r\n") || strings.IndexFunc(mimeType, unicode.IsControl) >= 0 {
		return errors.New("artifact mime type is invalid")
	}
	return nil
}

func fileFailed(envelope wire.Envelope, code, message string) wire.Ack {
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckRejected, AggregateRevision: envelope.AggregateRevision, ErrorCode: code, Error: message}
}
