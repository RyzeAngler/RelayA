package sessionfiles

import (
	"errors"
	"os"

	"github.com/suxuan/suxuan/src/backend/pkg/filelock"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// LockSession protects session mutations across Studio processes. Closing the
// held descriptor, including on process exit, releases its OS-owned lock.
func (Store) LockSession(projectRoot, sessionID string) (func() error, error) {
	return lockFile(projectRoot, sessionID, "session", true)
}

// LockDispatch allows memory journal transactions during an active dispatch.
func (Store) LockDispatch(projectRoot, sessionID string) (func() error, error) {
	return lockFile(projectRoot, sessionID, "dispatch", true)
}

func lockFile(projectRoot, sessionID, purpose string, nonblocking bool) (func() error, error) {
	if !chatroom.IsFileSession(sessionID) {
		return nil, chatroom.ErrInvalidArgument
	}
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return nil, err
	}
	for _, seg := range []string{"docs", ".suxuan", ".locks"} {
		child, e := openDirectory(root, seg, true)
		root.Close()
		if e != nil {
			return nil, e
		}
		root = child
	}
	defer root.Close()
	release, err := filelock.Acquire(root, sessionID+"-"+purpose, nonblocking)
	if errors.Is(err, filelock.ErrBusy) {
		return nil, chatroom.ErrConflict
	}
	return release, err
}
