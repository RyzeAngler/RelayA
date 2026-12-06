package sessionfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// OpenMemoryFile opens the public file for reading, creating an empty file
// during session initialization when requested.
func OpenMemoryFile(dir *os.Root, create bool) (*os.File, error) {
	if !create {
		return openCheckedMemory(dir, "memory.jsonl", os.O_RDONLY)
	}
	return OpenMemoryWriter(dir, true)
}

// OpenMemoryWriter only initializes a missing file when the session has no
// indexed entries. A missing indexed file must not be silently recreated.
func OpenMemoryWriter(dir *os.Root, initialize bool) (*os.File, error) {
	const name = "memory.jsonl"
	if initialize {
		file, err := openMemoryHandle(dir, name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
		if err == nil {
			if err = errors.Join(file.Sync(), syncDirectory(dir)); err != nil {
				file.Close()
				return nil, err
			}
			return file, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	f, err := openCheckedMemory(dir, name, os.O_RDWR)
	if errors.Is(err, fs.ErrNotExist) && !initialize {
		return nil, fmt.Errorf("%w: 已登记的共享记忆文件缺失 (%w)", chatroom.ErrConflict, fs.ErrNotExist)
	}
	return f, err
}

func openCheckedMemory(dir *os.Root, name string, flag int) (*os.File, error) {
	before, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: 共享记忆不是普通文件", chatroom.ErrConflict)
	}
	file, err := openMemoryHandle(dir, name, flag)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || !singleLink(file, after) {
		file.Close()
		return nil, errors.Join(fmt.Errorf("%w: 共享记忆文件已被替换或包含硬链接", chatroom.ErrConflict), err)
	}
	return file, nil
}

func initializeMemory(dir *os.Root) error {
	f, err := OpenMemoryFile(dir, true)
	if err != nil {
		return err
	}
	return f.Close()
}

// The session lock reserves this name. A stage has no authority before its
// matching SQLite intent is committed.
const rewriteStage = ".memory-rewrite.tmp"

func RemoveMemoryStage(dir *os.Root) error {
	f, err := openCheckedMemory(dir, rewriteStage, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = dir.Remove(rewriteStage); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func StageMemory(dir *os.Root, write func(io.Writer) error) error {
	f, err := openMemoryHandle(dir, rewriteStage, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func memoryDigest(dir *os.Root, name string) (string, error) {
	f, err := openCheckedMemory(dir, name, os.O_RDONLY)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), errors.Join(err, f.Close())
}

// PublishMemory continues a durable rewrite. Readers opening memory.jsonl
// see a complete file. A sharing violation leaves the old file and stage intact.
func PublishMemory(dir *os.Root, before, after string) error {
	current, err := memoryDigest(dir, "memory.jsonl")
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: 共享记忆正式文件缺失，已保留暂存文件", chatroom.ErrConflict)
	}
	if err != nil {
		return err
	}
	switch current {
	case after:
		// Identical edits can leave a stage even though the old digest already
		// matches the desired result. Preserve any unrelated staged bytes.
		staged, err := memoryDigest(dir, rewriteStage)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if staged != after {
			return fmt.Errorf("%w: 共享记忆暂存文件摘要不符，已保留原件", chatroom.ErrConflict)
		}
		if err = RemoveMemoryStage(dir); err != nil {
			return err
		}
	case before:
		staged, err := memoryDigest(dir, rewriteStage)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: 共享记忆暂存文件缺失，已保留正式文件", chatroom.ErrConflict)
		}
		if err != nil {
			return err
		}
		if staged != after {
			return fmt.Errorf("%w: 共享记忆暂存文件摘要不符，已保留原件", chatroom.ErrConflict)
		}
		if err = dir.Rename(rewriteStage, "memory.jsonl"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: 共享记忆文件与变更前后摘要均不符，已保留原件", chatroom.ErrConflict)
	}
	return syncDirectory(dir)
}
