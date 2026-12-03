package wire

import (
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
)

// TaskStatePayload carries the task snapshot and the immutable event that
// caused the snapshot to change. A snapshot makes delivery idempotent and
// gives the receiving Hub enough information to reconcile without replaying
// provider-specific commands.
type TaskStatePayload struct {
	Task    *task.Task            `json:"task"`
	Context *contextbundle.Bundle `json:"context,omitempty"`
	Attempt *task.Attempt         `json:"attempt,omitempty"`
	Session *agent.Session        `json:"session,omitempty"`
	Result  *result.Bundle        `json:"result,omitempty"`
	Event   *event.Event          `json:"event,omitempty"`
}
