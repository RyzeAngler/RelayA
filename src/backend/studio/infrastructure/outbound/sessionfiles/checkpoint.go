package sessionfiles

import (
	"errors"
	"fmt"
	"os"
	"path"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// WriteCheckpoint stores the explicitly requested native-session handover as
// an immutable file. The caller retains only its verified reference.
func (s Store) WriteCheckpoint(project, session, member, body string, at time.Time) (chatroom.DeliveryRef, error) {
	var ref chatroom.DeliveryRef
	if len(body) > maxArtifactBytes {
		return ref, fmt.Errorf("交接摘要超过 %d 字节", maxArtifactBytes)
	}
	dir, err := memberDirectory(project, session, member, true)
	if err != nil {
		return ref, err
	}
	defer dir.Close()
	name := "会话交接-" + at.UTC().Format("20060102-150405.000000000") + ".md"
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ref, err
	}
	_, err = f.WriteString(body)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return ref, err
	}
	if err = syncDirectory(dir); err != nil {
		return ref, err
	}
	return s.InspectDelivery(project, session, path.Join("docs", ".suxuan", session, member, name), "raw")
}
