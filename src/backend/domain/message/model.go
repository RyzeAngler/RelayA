// Package message defines direct and task-scoped collaboration messages.
package message

import (
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

// Kind identifies the purpose of a collaboration message.
type Kind string

const (
	// KindDirect is a lightweight message not attached to a task.
	KindDirect Kind = "direct"
	// KindComment is a task discussion comment.
	KindComment Kind = "comment"
	// KindQuestion requests input from another participant.
	KindQuestion Kind = "question"
	// KindAnswer responds to a task question.
	KindAnswer Kind = "answer"
	// KindProgress reports human or agent progress.
	KindProgress Kind = "progress"
)

// Message is a direct or task-scoped message.
type Message struct {
	ID           identity.MessageID
	TaskID       *identity.TaskID
	FromPersonID identity.PersonID
	FromAgentID  *identity.AgentID
	ToPersonID   identity.PersonID
	Kind         Kind
	Content      string
	CreatedAt    time.Time
}
