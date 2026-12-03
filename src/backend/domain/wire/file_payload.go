package wire

import "github.com/suxuan/suxuan/src/backend/domain/identity"

const FileChunkSize = 256 * 1024

// FileOffer describes a file before its chunks are delivered.
type FileOffer struct {
	ArtifactID  identity.ArtifactID `json:"artifact_id"`
	TaskID      identity.TaskID     `json:"task_id"`
	Name        string              `json:"name"`
	MIMEType    string              `json:"mime_type"`
	SizeBytes   int64               `json:"size_bytes"`
	SHA256      string              `json:"sha256"`
	ChunkSize   int                 `json:"chunk_size"`
	TotalChunks int                 `json:"total_chunks"`
}

// FileChunk is independently idempotent: a receiver may write the same
// offset more than once while an outbox message is retried.
type FileChunk struct {
	ArtifactID identity.ArtifactID `json:"artifact_id"`
	TaskID     identity.TaskID     `json:"task_id"`
	Index      int                 `json:"index"`
	Offset     int64               `json:"offset"`
	Data       []byte              `json:"data"`
}

// FileComplete closes a transfer only after the receiver verifies both size
// and SHA-256 against the original offer.
type FileComplete struct {
	ArtifactID identity.ArtifactID `json:"artifact_id"`
	TaskID     identity.TaskID     `json:"task_id"`
	SizeBytes  int64               `json:"size_bytes"`
	SHA256     string              `json:"sha256"`
}
