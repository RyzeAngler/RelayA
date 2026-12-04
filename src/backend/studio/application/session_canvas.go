package application

import (
	"context"
	"errors"
	"io/fs"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type canvasFiles interface {
	SyncGraph(string, []chatroom.ExecutionPlan) error
	ReadCanvas(string, string) (chatroom.Canvas, error)
}

// ReadSessionCanvas repairs a missing or stale projection from durable
// execution references, including after a process stopped before publishing.
func (s *PlanScheduler) ReadSessionCanvas(ctx context.Context, roomID, session string) (chatroom.Canvas, error) {
	empty := chatroom.Canvas{SessionID: session, Nodes: []chatroom.CanvasNode{}, Edges: []chatroom.CanvasEdge{}, Revisions: map[string]int64{}}
	room, err := s.turns.config.Rooms.GetRoom(ctx, roomID)
	if err != nil {
		return empty, err
	}
	if !chatroom.IsFileSession(session) || room.ActiveSessionID != session {
		return empty, chatroom.ErrConflict
	}
	project, err := s.turns.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return empty, err
	}
	plans, err := s.plans.ListPlans(ctx, roomID, session)
	if err != nil {
		return empty, err
	}
	if len(plans) == 0 {
		return empty, nil
	}
	files, ok := s.PlanArtifacts.(canvasFiles)
	if !ok {
		return empty, errors.New("未配置协作画布文件服务")
	}
	canvas, err := files.ReadCanvas(project.RootPath, session)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return empty, err
	}
	fresh := err == nil
	for _, p := range plans {
		if canvas.Revisions[p.ID] < p.Revision {
			fresh = false
			break
		}
	}
	if fresh {
		return canvas, nil
	}
	if err = files.SyncGraph(project.RootPath, plans); err != nil {
		return empty, err
	}
	return files.ReadCanvas(project.RootPath, session)
}
