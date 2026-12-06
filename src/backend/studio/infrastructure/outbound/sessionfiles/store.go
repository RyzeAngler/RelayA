// Package sessionfiles confines collaboration artifacts to their owning session.
package sessionfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type Store struct{}

const maxArtifactBytes = 8 << 20

// OpenSessionDirectory returns a directory handle confined to the current project and session.
func OpenSessionDirectory(projectRoot, sessionID string, create bool) (*os.Root, error) {
	if !filepath.IsLocal(sessionID) || strings.ContainsAny(sessionID, "/\\") || sessionID == "." {
		return nil, fmt.Errorf("%w: invalid session directory", chatroom.ErrInvalidArgument)
	}
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return nil, err
	}
	for _, segment := range []string{"docs", ".suxuan", sessionID} {
		child, err := openDirectory(root, segment, create)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}
