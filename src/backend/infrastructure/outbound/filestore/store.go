// Package filestore implements host filesystem operations for application
// services so use cases remain independent of os and syscall packages.
package filestore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/relaya/relaya/src/backend/application"
)

// Store implements application.DirectoryValidator, application.ArtifactFileStore,
// and application.ResultStagingStore against the local OS filesystem.
type Store struct{}

// New returns a local filesystem store.
func New() *Store { return &Store{} }

// ValidateReadableDir verifies that path is an existing absolute directory.
func (Store) ValidateReadableDir(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || !filepath.IsAbs(value) {
		return "", fmt.Errorf("local_working_directory must be an absolute path: %w", application.ErrInvalidArgument)
	}
	info, err := os.Stat(value)
	if err != nil {
		return "", fmt.Errorf("local_working_directory is unavailable: %w", application.ErrInvalidArgument)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("local_working_directory is not a directory: %w", application.ErrInvalidArgument)
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("normalize local_working_directory: %w", application.ErrInvalidArgument)
	}
	return abs, nil
}

// ValidateWritableDir verifies that path is an existing writable absolute directory.
func (Store) ValidateWritableDir(path string) error {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return application.ErrSettingsPathInvalid
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o200 == 0 {
		return application.ErrSettingsPathInvalid
	}
	return nil
}

// EnsureDir resolves dir to an absolute path and ensures it exists with 0700 permissions.
func (Store) EnsureDir(dir string) (string, error) {
	absoluteDirectory, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return "", fmt.Errorf("resolve directory: %w", err)
	}
	if err := os.MkdirAll(absoluteDirectory, 0o700); err != nil {
		return "", fmt.Errorf("create directory: %w", err)
	}
	return absoluteDirectory, nil
}

// InspectRegularFile validates that path points to a regular file and computes its SHA-256 digest.
func (Store) InspectRegularFile(path string) (application.LocalFileInfo, error) {
	absPath, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return application.LocalFileInfo{}, err
	}
	file, err := os.Open(absPath)
	if err != nil {
		return application.LocalFileInfo{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return application.LocalFileInfo{}, err
	}
	if !info.Mode().IsRegular() {
		return application.LocalFileInfo{}, errors.New("artifact path is not a regular file")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return application.LocalFileInfo{}, err
	}
	return application.LocalFileInfo{
		AbsolutePath: absPath,
		BaseName:     filepath.Base(absPath),
		SizeBytes:    info.Size(),
		SHA256:       hex.EncodeToString(digest.Sum(nil)),
	}, nil
}

// OpenForRead opens path for sequential reading and returns its current byte size.
func (Store) OpenForRead(path string) (application.ReadSeekCloser, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// OpenVerified opens a regular file, validates its size and SHA-256 digest,
// and rewinds it to offset 0 before returning it to the caller.
func (Store) OpenVerified(path string, expectedSize int64, expectedSHA256 string) (application.ReadSeekCloser, error) {
	lstat, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, application.ErrArtifactIntegrity
		}
		return nil, fmt.Errorf("inspect artifact: %w", err)
	}
	if !lstat.Mode().IsRegular() {
		return nil, application.ErrArtifactIntegrity
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, application.ErrArtifactIntegrity
		}
		return nil, fmt.Errorf("open artifact: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat artifact: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != expectedSize {
		_ = file.Close()
		return nil, application.ErrArtifactIntegrity
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("hash artifact: %w", err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != expectedSHA256 {
		_ = file.Close()
		return nil, application.ErrArtifactIntegrity
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("rewind artifact: %w", err)
	}
	return file, nil
}

// ExportVerified copies src into a Hub-controlled cache directory using
// os.OpenRoot, verifies size and SHA-256, fsyncs the file, and returns its path.
func (Store) ExportVerified(cacheDir string, src io.Reader, expectedSize int64, expectedSHA256 string) (string, int64, error) {
	if !filepath.IsAbs(cacheDir) {
		return "", 0, errors.New("Hub result cache requires an absolute file directory")
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", 0, err
	}
	info, err := os.Lstat(cacheDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", 0, application.ErrArtifactIntegrity
	}
	root, err := os.OpenRoot(cacheDir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	// The export name never includes model or remote filenames.
	name := uuid.NewString()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = root.Remove(name)
		}
	}()
	digest := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(file, digest), src)
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil {
		return "", 0, copyErr
	}
	if syncErr != nil {
		return "", 0, syncErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	if size != expectedSize || hex.EncodeToString(digest.Sum(nil)) != expectedSHA256 {
		return "", 0, application.ErrArtifactIntegrity
	}
	keep = true
	return filepath.Join(cacheDir, name), size, nil
}

// PreparePart creates or opens a .part regular file and sizes it to size bytes.
func (Store) PreparePart(partPath string, size int64) error {
	file, err := openArtifactPart(partPath)
	if err != nil {
		return err
	}
	if info, statErr := file.Stat(); statErr != nil {
		err = statErr
	} else if info.Size() != size {
		err = file.Truncate(size)
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// WritePartAt writes one chunk into a .part regular file at the given offset.
func (Store) WritePartAt(partPath string, data []byte, offset int64) error {
	file, err := openArtifactPart(partPath)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteAt(data, offset)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// VerifyFile reports whether path exists and matches expectedSize and expectedSHA256.
func (Store) VerifyFile(path string, expectedSize int64, expectedSHA256 string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, file)
	if err != nil {
		return false, err
	}
	return size == expectedSize && hex.EncodeToString(digest.Sum(nil)) == expectedSHA256, nil
}

// PromotePart verifies and fsyncs partPath, confirms finalPath is unoccupied,
// atomically renames partPath to finalPath, and fsyncs the parent directory.
func (Store) PromotePart(partPath, finalPath string, expectedSize int64, expectedSHA256 string) (application.PromoteResult, error) {
	file, err := os.OpenFile(partPath, os.O_RDWR, 0)
	if err != nil {
		return application.PromoteResult{}, err
	}
	digest := sha256.New()
	size, copyErr := io.Copy(digest, file)
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil {
		return application.PromoteResult{}, copyErr
	}
	if syncErr != nil {
		return application.PromoteResult{}, fmt.Errorf("sync received artifact: %w", syncErr)
	}
	if closeErr != nil {
		return application.PromoteResult{}, closeErr
	}
	if size != expectedSize || hex.EncodeToString(digest.Sum(nil)) != expectedSHA256 {
		return application.PromoteResult{IntegrityFailed: true}, nil
	}
	if _, statErr := os.Stat(finalPath); statErr == nil {
		return application.PromoteResult{FinalConflict: true}, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return application.PromoteResult{}, fmt.Errorf("inspect received artifact destination: %w", statErr)
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return application.PromoteResult{}, err
	}
	if err := syncDirectory(filepath.Dir(finalPath)); err != nil {
		return application.PromoteResult{}, fmt.Errorf("sync received artifact directory: %w", err)
	}
	return application.PromoteResult{}, nil
}

func openArtifactPart(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, errors.New("artifact part is not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	info, err = os.Lstat(path)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errors.New("artifact part is not a regular file")
	}
	return file, nil
}

var (
	_ application.DirectoryValidator = (*Store)(nil)
	_ application.ArtifactFileStore  = (*Store)(nil)
	_ application.ResultStagingStore = (*Store)(nil)
)
