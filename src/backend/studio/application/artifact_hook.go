package application

import "github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"

// SessionFiles is the on-disk delivery boundary for UUID sessions.
type SessionFiles interface {
	LockDispatch(root, session string) (func() error, error)
	EnsureMember(root, session, dir string) error
	SnapshotMember(root, session, dir string, regularOnly bool) ([]string, error)
	InspectDelivery(root, session, file, format string) (chatroom.DeliveryRef, error)
	InspectReportedDelivery(root, session, file, format string, before []string) (chatroom.DeliveryRef, error)
	VerifyDelivery(root, session string, ref chatroom.DeliveryRef) error
	ReadCurrentDelivery(root, session, file string, published []chatroom.DeliveryRef) (string, error)
	ReadDelivery(root, session string, ref chatroom.DeliveryRef) (string, error)
	RequireNewOutput(root, session, file string) error
}
