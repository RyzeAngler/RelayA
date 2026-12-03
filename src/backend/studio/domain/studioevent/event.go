// Package studioevent defines transport-independent Studio notifications.
package studioevent

import (
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type Event struct {
	chatroom.RoomEvent
	Service *agentruntime.BackgroundService `json:"service,omitempty"`
}

// Clone prevents one subscriber from mutating another subscriber's payload.
func (e Event) Clone() Event {
	if e.Service != nil {
		v := *e.Service
		v.Args = append([]string{}, v.Args...)
		if v.StartedAt != nil {
			stamp := *v.StartedAt
			v.StartedAt = &stamp
		}
		e.Service = &v
	}
	if e.Agent != nil {
		v := *e.Agent
		e.Agent = &v
	}
	if e.StreamEvent != nil {
		v := cloneStream(*e.StreamEvent)
		e.StreamEvent = &v
	}
	if e.Message != nil {
		v := *e.Message
		v.TouchedFiles = append([]string{}, v.TouchedFiles...)
		v.TraceSteps = make([]agentruntime.NormalizedStreamEvent, len(v.TraceSteps))
		for i, step := range e.Message.TraceSteps {
			v.TraceSteps[i] = cloneStream(step)
		}
		v.ConflictAlert = cloneConflict(v.ConflictAlert)
		e.Message = &v
	}
	e.Conflict = cloneConflict(e.Conflict)
	return e
}
func cloneStream(v agentruntime.NormalizedStreamEvent) agentruntime.NormalizedStreamEvent {
	v.RawJSON = append([]byte(nil), v.RawJSON...)
	v.TouchedFiles = append([]string{}, v.TouchedFiles...)
	return v
}
func cloneConflict(value *chatroom.FileConflictAlert) *chatroom.FileConflictAlert {
	if value == nil {
		return nil
	}
	v := *value
	v.Files = append([]string{}, v.Files...)
	v.MessageIDs = append([]string{}, v.MessageIDs...)
	v.RoomAgentIDs = append([]string{}, v.RoomAgentIDs...)
	return &v
}
