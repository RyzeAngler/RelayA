package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type GitDiffReader interface {
	ReadDiff(context.Context, string) (chatroom.GitDiff, error)
}
