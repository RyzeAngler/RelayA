package filestore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// EnsureRoot creates and returns the controlled results root directory.
func (Store) EnsureRoot(fileDir string) (string, error) {
	root, err := filepath.Abs(strings.TrimSpace(fileDir))
	if err != nil {
		return "", fmt.Errorf("resolve result collector file directory: %w", err)
	}
	resultRoot := filepath.Join(root, "results")
	if err := os.MkdirAll(resultRoot, 0o700); err != nil {
		return "", fmt.Errorf("create result collector directory: %w", err)
	}
	return resultRoot, nil
}

// EnsureAttemptDir creates and returns the staging directory for one attempt.
func (Store) EnsureAttemptDir(resultRoot, attemptID string) (string, error) {
	directory := filepath.Join(resultRoot, attemptID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", fmt.Errorf("create result staging directory: %w", err)
	}
	return directory, nil
}

// ReadBoundedRegularFile reads a regular file strictly inside root up to maxBytes.
func (Store) ReadBoundedRegularFile(root, filePath string, maxBytes int64) ([]byte, error) {
	if err := validateRegularFileUnder(root, filePath); err != nil {
		return nil, err
	}
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if info.Size() > maxBytes {
		_ = file.Close()
		return nil, errors.New("result manifest exceeds maximum size")
	}
	value, readErr := io.ReadAll(io.LimitReader(file, maxBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if int64(len(value)) > maxBytes {
		return nil, errors.New("result manifest exceeds maximum size")
	}
	return value, nil
}

// ResolveAndHashResultFile validates that rawPath stays within root without
// traversing symlinks, then computes its bounded byte size and SHA-256 digest.
func (Store) ResolveAndHashResultFile(root, rawPath string, maxBytes int64) (string, string, int64, string, error) {
	relative, fullPath, err := resolveResultPath(root, rawPath)
	if err != nil {
		return "", "", 0, "", err
	}
	size, sha256Hex, err := hashResultFile(root, fullPath, maxBytes)
	if err != nil {
		return "", "", 0, "", err
	}
	return relative, fullPath, size, sha256Hex, nil
}

// ValidateResultDirectory ensures no symlinks, non-regular files, or undeclared
// files exist inside directory.
func (Store) ValidateResultDirectory(directory, manifestName string, declared map[string]struct{}) error {
	err := filepath.WalkDir(directory, func(currentPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if currentPath == directory {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("result directory contains symbolic link %q", currentPath)
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("result directory contains non-regular file %q", currentPath)
		}
		relative, err := filepath.Rel(directory, currentPath)
		if err != nil {
			return err
		}
		if relative == manifestName {
			return nil
		}
		key := normalizeManifestKey(relative)
		if _, ok := declared[key]; !ok {
			return fmt.Errorf("result file %q is not declared in the manifest", relative)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("validate result directory: %w", err)
	}
	return nil
}

// NormalizeManifestKey normalizes relative manifest keys for platform path sensitivity.
func (Store) NormalizeManifestKey(relative string) string {
	return normalizeManifestKey(relative)
}

func normalizeManifestKey(relative string) string {
	if os.PathSeparator == '\\' {
		return strings.ToLower(relative)
	}
	return relative
}

func hashResultFile(root, filePath string, maxFileBytes int64) (int64, string, error) {
	if err := validateRegularFileUnder(root, filePath); err != nil {
		return 0, "", err
	}
	file, err := os.Open(filePath)
	if err != nil {
		return 0, "", err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return 0, "", err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return 0, "", errors.New("result path is not a regular file")
	}
	digest := sha256.New()
	size, copyErr := io.Copy(digest, io.LimitReader(file, maxFileBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		return 0, "", copyErr
	}
	if closeErr != nil {
		return 0, "", closeErr
	}
	if size > maxFileBytes {
		return 0, "", errors.New("result file exceeds maximum size")
	}
	after, err := os.Stat(filePath)
	if err != nil {
		return 0, "", err
	}
	if after.Size() != size {
		return 0, "", errors.New("result file changed while collecting")
	}
	return size, hex.EncodeToString(digest.Sum(nil)), nil
}

func resolveResultPath(root, rawPath string) (string, string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" || strings.ContainsAny(rawPath, "\x00\\:") || path.IsAbs(rawPath) || filepath.IsAbs(rawPath) {
		return "", "", fmt.Errorf("result path %q is not a relative portable path", rawPath)
	}
	clean := filepath.Clean(filepath.FromSlash(rawPath))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", "", fmt.Errorf("result path %q escapes the staging directory", rawPath)
	}
	fullPath := filepath.Join(root, clean)
	relative, err := filepath.Rel(root, fullPath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) || filepath.IsAbs(relative) {
		return "", "", fmt.Errorf("result path %q escapes the staging directory", rawPath)
	}
	if err := validateRegularFileUnder(root, fullPath); err != nil {
		return "", "", fmt.Errorf("validate result path %q: %w", rawPath, err)
	}
	return relative, fullPath, nil
}

func validateRegularFileUnder(root, filePath string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	filePath, err = filepath.Abs(filePath)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(root, filePath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) || filepath.IsAbs(relative) {
		return errors.New("result path escapes its staging directory")
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return errors.New("result staging directory is not a real directory")
	}
	parts := strings.Split(relative, string(os.PathSeparator))
	cursor := root
	for index, part := range parts {
		cursor = filepath.Join(cursor, part)
		info, statErr := os.Lstat(cursor)
		if statErr != nil {
			return statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("symbolic link parent is not allowed in result paths")
		}
		if index == len(parts)-1 {
			if !info.Mode().IsRegular() {
				return errors.New("result path is not a regular file")
			}
			continue
		}
		if !info.IsDir() {
			return errors.New("result path parent is not a directory")
		}
	}
	return nil
}
