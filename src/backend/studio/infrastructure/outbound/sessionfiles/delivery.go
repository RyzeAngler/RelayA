package sessionfiles

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func safeSegment(name string) bool {
	return filepath.IsLocal(name) && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func openDirectory(parent *os.Root, name string, create bool) (*os.Root, error) {
	// ".suxuan" is the fixed directory above all session roots.
	if create {
		if err := parent.Mkdir(name, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("unsafe artifact directory %q", name)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(before, opened) {
		child.Close()
		return nil, fmt.Errorf("artifact directory changed: %q", name)
	}
	return child, nil
}

func memberDirectory(projectRoot, sessionID, member string, create bool) (*os.Root, error) {
	if !chatroom.IsFileSession(sessionID) || !safeSegment(member) {
		return nil, fmt.Errorf("%w: invalid member directory %q", chatroom.ErrInvalidArgument, member)
	}
	s, err := OpenSessionDirectory(projectRoot, sessionID, create)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return openDirectory(s, member, create)
}

func deliveryLocation(sessionID, artifact string) (string, string, error) {
	prefix := path.Join("docs", ".suxuan", sessionID) + "/"
	relative, ok := strings.CutPrefix(artifact, prefix)
	member, name, split := strings.Cut(relative, "/")
	if !ok || !split || !safeSegment(member) || !safeSegment(name) {
		return "", "", fmt.Errorf("%w: invalid member artifact path %q", chatroom.ErrInvalidArgument, artifact)
	}
	return member, name, nil
}

func (Store) EnsureMember(projectRoot, sessionID, member string) error {
	dir, err := memberDirectory(projectRoot, sessionID, member, true)
	if err != nil {
		return err
	}
	if err := dir.Close(); err != nil {
		return err
	}
	session, err := OpenSessionDirectory(projectRoot, sessionID, false)
	if err != nil {
		return err
	}
	defer session.Close()
	return initializeMemory(session)
}

func (Store) SnapshotMember(projectRoot, sessionID, member string, regularOnly bool) ([]string, error) {
	dir, err := memberDirectory(projectRoot, sessionID, member, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if safeSegment(entry.Name()) && (!regularOnly || entry.Type().IsRegular()) {
			files = append(files, path.Join("docs", ".suxuan", sessionID, member, entry.Name()))
		}
	}
	return files, nil
}

func (Store) RequireNewOutput(projectRoot, sessionID, output string) error {
	member, name, err := deliveryLocation(sessionID, output)
	if err != nil {
		return err
	}
	dir, err := memberDirectory(projectRoot, sessionID, member, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	_, err = dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("产物路径已存在：%s", output)
	}
	return err
}

type deliveryPathCheck func(*os.Root, string, os.FileInfo) error

func loadDelivery(projectRoot, sessionID, artifact string, publish bool, checkPath deliveryPathCheck) (*os.File, []byte, error) {
	member, name, err := deliveryLocation(sessionID, artifact)
	if err != nil {
		return nil, nil, err
	}
	dir, err := memberDirectory(projectRoot, sessionID, member, false)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("交付文件必须是普通文件：%s", artifact)
	}
	open := openRegular
	if publish && info.Mode().Perm()&0222 != 0 {
		open = openPublish
	}
	f, err := open(dir, name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || !singleLink(f, opened) {
		f.Close()
		return nil, nil, fmt.Errorf("产物身份或硬链接不符合交付要求：%s", artifact)
	}
	if checkPath != nil {
		if err := checkPath(dir, name, opened); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	if info.Size() > maxArtifactBytes {
		f.Close()
		return nil, nil, fmt.Errorf("产物 %s 有 %d 字节，上限 %d", artifact, info.Size(), maxArtifactBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxArtifactBytes+1))
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if len(data) > maxArtifactBytes {
		f.Close()
		return nil, nil, fmt.Errorf("产物 %s 超过 %d 字节", artifact, maxArtifactBytes)
	}
	after, err := dir.Lstat(name)
	if err != nil || !os.SameFile(info, after) || info.ModTime() != after.ModTime() || int64(len(data)) != after.Size() {
		f.Close()
		return nil, nil, fmt.Errorf("读取期间产物发生变化：%s", artifact)
	}
	return f, data, nil
}

func refFor(artifact string, data []byte) chatroom.DeliveryRef {
	sum := sha256.Sum256(data)
	return chatroom.DeliveryRef{Path: artifact, SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(data))}
}

func (Store) InspectDelivery(root, id, artifact, format string) (chatroom.DeliveryRef, error) {
	return inspectDelivery(root, id, artifact, format, nil)
}

func (Store) InspectReportedDelivery(root, id, artifact, format string, before []string) (chatroom.DeliveryRef, error) {
	return inspectDelivery(root, id, artifact, format, func(dir *os.Root, name string, info os.FileInfo) error {
		if err := checkStoredName(dir, name); err != nil {
			return err
		}
		for _, candidate := range before {
			same, err := sameDeliveryPath(dir, artifact, candidate, info)
			if err != nil {
				return err
			}
			if same {
				return errors.New("文件在本轮开始前已存在")
			}
		}
		return nil
	})
}

func inspectDelivery(root, id, artifact, format string, checkPath deliveryPathCheck) (chatroom.DeliveryRef, error) {
	f, data, err := loadDelivery(root, id, artifact, true, checkPath)
	if err != nil {
		return chatroom.DeliveryRef{}, fmt.Errorf("%s: %w", artifact, err)
	}
	defer f.Close()
	if len(data) == 0 {
		return chatroom.DeliveryRef{}, fmt.Errorf("空交付文件：%s", artifact)
	}
	switch format {
	case "", "stage-markdown":
		if !strings.EqualFold(path.Ext(artifact), ".md") {
			return chatroom.DeliveryRef{}, fmt.Errorf("阶段文档需要 .md 扩展名：%s", artifact)
		}
		if err := validateStage(data); err != nil {
			return chatroom.DeliveryRef{}, fmt.Errorf("%s: %w", artifact, err)
		}
	case "json":
		if !utf8.Valid(data) || !json.Valid(data) {
			return chatroom.DeliveryRef{}, fmt.Errorf("%s: JSON 格式错误", artifact)
		}
	case "raw":
	default:
		return chatroom.DeliveryRef{}, fmt.Errorf("%w: 未知交付格式 %q", chatroom.ErrInvalidArgument, format)
	}
	info, err := f.Stat()
	if err != nil {
		return chatroom.DeliveryRef{}, err
	}
	if info.Mode().Perm()&0222 != 0 {
		if err := f.Sync(); err != nil {
			return chatroom.DeliveryRef{}, err
		}
		if err := f.Chmod(info.Mode().Perm() &^ 0222); err != nil {
			return chatroom.DeliveryRef{}, err
		}
	}
	return refFor(artifact, data), nil
}

func (Store) ReadDelivery(root, id string, ref chatroom.DeliveryRef) (string, error) {
	f, data, err := loadDelivery(root, id, ref.Path, false, nil)
	if errors.Is(err, fs.ErrNotExist) {
		return "", chatroom.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if refFor(ref.Path, data) != ref {
		return "", fmt.Errorf("%w: 已交付文件内容已变化：%s", chatroom.ErrConflict, ref.Path)
	}
	return string(data), nil
}
func (s Store) VerifyDelivery(root, id string, ref chatroom.DeliveryRef) error {
	_, err := s.ReadDelivery(root, id, ref)
	return err
}

// ReadCurrentDelivery is a read-only view of a reported historical path. It
// never publishes, changes mode, or implies that these bytes were delivered.
func (Store) ReadCurrentDelivery(root, id, filename string, published []chatroom.DeliveryRef) (string, error) {
	format := chatroom.ReportedFormat(filename)
	if format == "" {
		return "", fmt.Errorf("%w: 不支持该文件格式", chatroom.ErrInvalidArgument)
	}
	var matching []chatroom.DeliveryRef
	f, data, err := loadDelivery(root, id, filename, false, func(dir *os.Root, name string, info os.FileInfo) error {
		if err := checkStoredName(dir, name); err != nil {
			return err
		}
		for _, receipt := range published {
			same, err := sameDeliveryPath(dir, filename, receipt.Path, info)
			if err != nil {
				return err
			}
			if same {
				matching = append(matching, receipt)
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return "", chatroom.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if len(matching) != 0 {
		actual := refFor(filename, data)
		for _, ref := range matching {
			if actual.Bytes != ref.Bytes || actual.SHA256 != ref.SHA256 {
				return "", fmt.Errorf("%w: 已交付文件内容已变化：%s", chatroom.ErrConflict, ref.Path)
			}
		}
		return string(data), nil
	}
	if len(data) == 0 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || (format == "json" && !json.Valid(data)) {
		return "", fmt.Errorf("%w: 当前文件不是有效的可预览文本", chatroom.ErrConflict)
	}
	return string(data), nil
}

// A reported path must use the name actually present in the directory. A
// successful lookup alone also accepts aliases on case-folding volumes.
func checkStoredName(dir *os.Root, name string) error {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return nil
		}
	}
	return fmt.Errorf("%w: 交付路径与磁盘文件名不一致：%s", chatroom.ErrConflict, name)
}

// Older receipts may use a spelling that resolves to the same file even
// after a case-only rename. A missing case variant may be a rename, while
// two names that still resolve to different files remain independent.
func sameDeliveryPath(dir *os.Root, artifact, candidate string, target os.FileInfo) (bool, error) {
	if candidate == artifact {
		return true, nil
	}
	name := path.Base(candidate)
	if !strings.EqualFold(path.Dir(candidate), path.Dir(artifact)) || !safeSegment(name) {
		return false, nil
	}
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return strings.EqualFold(name, path.Base(artifact)), nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(info, target), nil
}
