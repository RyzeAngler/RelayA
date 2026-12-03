package application

import (
	"io"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/artifact"
)

// DirectoryValidator abstracts host filesystem directory checks so application
// use cases never depend directly on OS filesystem syscalls.
type DirectoryValidator interface {
	ValidateReadableDir(path string) (string, error)
	ValidateWritableDir(path string) error
}

// LocalFileInfo captures metadata computed from a local regular file.
type LocalFileInfo struct {
	AbsolutePath string
	BaseName     string
	SizeBytes    int64
	SHA256       string
}

// PromoteResult describes the outcome of verifying and promoting a received
// .part artifact file into its final destination.
type PromoteResult struct {
	IntegrityFailed bool
	FinalConflict   bool
}

// ArtifactFileStore encapsulates all host filesystem operations for artifact
// registration, chunk streaming, verified reads, atomic promotion, and exports.
type ArtifactFileStore interface {
	EnsureDir(dir string) (string, error)
	InspectRegularFile(path string) (LocalFileInfo, error)
	OpenForRead(path string) (ReadSeekCloser, int64, error)
	OpenVerified(path string, expectedSize int64, expectedSHA256 string) (ReadSeekCloser, error)
	ExportVerified(cacheDir string, src io.Reader, expectedSize int64, expectedSHA256 string) (exportPath string, size int64, err error)
	PreparePart(partPath string, size int64) error
	WritePartAt(partPath string, data []byte, offset int64) error
	VerifyFile(path string, expectedSize int64, expectedSHA256 string) (bool, error)
	PromotePart(partPath, finalPath string, expectedSize int64, expectedSHA256 string) (PromoteResult, error)
}

// ResultStagingStore encapsulates the controlled local filesystem contract for
// provider result staging directories and manifest/file inspection.
type ResultStagingStore interface {
	EnsureRoot(fileDir string) (string, error)
	EnsureAttemptDir(resultRoot, attemptID string) (string, error)
	ReadBoundedRegularFile(root, filePath string, maxBytes int64) ([]byte, error)
	ResolveAndHashResultFile(root, rawPath string, maxBytes int64) (relative, fullPath string, size int64, sha256Hex string, err error)
	ValidateResultDirectory(directory, manifestName string, declared map[string]struct{}) error
	NormalizeManifestKey(relative string) string
}

// VisibleArtifact is the persistence-layer metadata returned before opening and
// verifying the file bytes through ArtifactFileStore.
type VisibleArtifact struct {
	ID        string
	Name      string
	MIMEType  string
	SizeBytes int64
	SHA256    string
	Path      string
	Status    artifact.Status
	UpdatedAt time.Time
}
