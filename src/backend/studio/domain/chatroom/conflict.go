package chatroom

import (
	"errors"
	"sort"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type FileConflictAlert struct {
	Files        []string  `json:"files"`
	RoomAgentIDs []string  `json:"room_agent_ids"`
	MessageIDs   []string  `json:"message_ids,omitempty"`
	Message      string    `json:"message"`
	DetectedAt   time.Time `json:"detected_at"`
}

type ActiveFileTouch struct {
	RoomAgentID, MessageID string
	Files                  []string
}

// DetectFileConflicts compares already-canonical project-relative file paths.
// It contains no filesystem or clock dependency and never locks an execution.
func DetectFileConflicts(touches []ActiveFileTouch) []FileConflictAlert {
	owners := make(map[string]map[string]string)
	for _, touch := range touches {
		for _, file := range touch.Files {
			if owners[file] == nil {
				owners[file] = make(map[string]string)
			}
			owners[file][touch.RoomAgentID] = touch.MessageID
		}
	}
	paths := make([]string, 0, len(owners))
	for file := range owners {
		paths = append(paths, file)
	}
	sort.Strings(paths)
	alerts := []FileConflictAlert{}
	for _, file := range paths {
		if len(owners[file]) < 2 {
			continue
		}
		alert := FileConflictAlert{Files: []string{file}, RoomAgentIDs: []string{}, MessageIDs: []string{}, Message: "文件修改重叠提醒"}
		for agent := range owners[file] {
			alert.RoomAgentIDs = append(alert.RoomAgentIDs, agent)
		}
		sort.Strings(alert.RoomAgentIDs)
		for _, agent := range alert.RoomAgentIDs {
			alert.MessageIDs = append(alert.MessageIDs, owners[file][agent])
		}
		alerts = append(alerts, alert)
	}
	return alerts
}

type GitSnapshot struct {
	Branch       string   `json:"branch"`
	ChangedFiles []string `json:"changed_files"`
	DiffStat     string   `json:"diff_stat"`
}

type HandoffPolicy struct {
	MaxHops int `json:"max_hops"`
}

func (p HandoffPolicy) Validate(hops int, explicit bool) error {
	if !explicit {
		return errors.New("handoff must be explicitly requested; assistant text cannot schedule turns")
	}
	if hops < 0 || p.MaxHops < 0 || hops > p.MaxHops {
		return errors.New("handoff hop limit exceeded")
	}
	return nil
}

type RoomEvent struct {
	SessionID          string                              `json:"session_id,omitempty"`
	ClientSubmissionID string                              `json:"client_submission_id,omitempty"`
	Run                *Run                                `json:"run,omitempty"`
	Turn               *Turn                               `json:"turn,omitempty"`
	ID                 string                              `json:"id"`
	Type               string                              `json:"type"`
	RoomID             string                              `json:"room_id"`
	ProjectID          string                              `json:"project_id"`
	RoomAgentID        string                              `json:"room_agent_id,omitempty"`
	Message            *RoomMessage                        `json:"message,omitempty"`
	Agent              *RoomAgent                          `json:"agent,omitempty"`
	Conflict           *FileConflictAlert                  `json:"conflict,omitempty"`
	StreamEvent        *agentruntime.NormalizedStreamEvent `json:"stream_event,omitempty"`
	OccurredAt         time.Time                           `json:"occurred_at"`
}
