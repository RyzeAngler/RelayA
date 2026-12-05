package sessionfiles

import (
	"errors"
	"io/fs"
	"os"
)

// OpenMemoryFile opens the session journal for reading, or for append and repair
// when create is true. The caller holds the session lock during mutations.
func OpenMemoryFile(dir *os.Root, create bool) (*os.File, error) {
	const name = "memory.jsonl"
	if create {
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
	before, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("共享记忆不是普通文件")
	}
	flag := os.O_RDONLY
	if create {
		flag = os.O_RDWR
	}
	file, err := openMemoryHandle(dir, name, flag)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || !singleLink(file, after) {
		file.Close()
		return nil, errors.Join(errors.New("共享记忆文件已被替换或包含硬链接"), err)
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
