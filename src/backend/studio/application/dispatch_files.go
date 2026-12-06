package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *TurnRunner) beginDelivery(job *roomJob, agent chatroom.RoomAgent) error {
	files := s.config.Files
	root, run, node := job.project.RootPath, job.run, job.turn
	if err := files.EnsureMember(root, run.SessionID, agent.ArtifactDir); err != nil {
		return err
	}
	for _, spec := range node.Outputs {
		if err := files.RequireNewOutput(root, run.SessionID, spec.Path); err != nil {
			return err
		}
	}
	if err := s.verifyInputs(job.context, files, root, run, node); err != nil {
		return err
	}
	before, err := files.SnapshotMember(root, run.SessionID, agent.ArtifactDir, false)
	job.before = before
	return err
}

func (s *TurnRunner) verifyInputs(ctx context.Context, files SessionFiles, root string, run chatroom.Run, node chatroom.Turn) error {
	prefix := path.Join("docs", ".suxuan") + "/"
	var managed []string
	for _, file := range node.InputFiles {
		if strings.HasPrefix(file, prefix) {
			managed = append(managed, file)
		}
	}
	if len(managed) == 0 {
		return nil
	}
	history, err := s.config.Runs.ListRuns(ctx, run.RoomID, run.SessionID)
	if err != nil {
		return err
	}
	refs := map[string]chatroom.DeliveryRef{}
	for _, graph := range history {
		for _, n := range graph.Turns {
			for _, ref := range n.Deliveries {
				refs[ref.Path] = ref
			}
		}
	}
	for _, file := range managed {
		ref, ok := refs[file]
		if !ok {
			return fmt.Errorf("输入尚未交付：%s", file)
		}
		if err := files.VerifyDelivery(root, run.SessionID, ref); err != nil {
			return err
		}
	}
	return nil
}

// Resolve explicitly reported paths against newly created files. Directory changes
// alone never choose what is delivered, and existing files are never re-published.
func (s *TurnRunner) finishDelivery(ctx context.Context, job *roomJob, agent chatroom.RoomAgent) ([]chatroom.DeliveryRef, error) {
	files, root, run, node := s.config.Files, job.project.RootPath, job.run, job.turn
	if err := s.verifyInputs(ctx, files, root, run, node); err != nil {
		return nil, err
	}
	if node.DeliveryMode == "chat" && len(node.Outputs) == 0 {
		var refs []chatroom.DeliveryRef
		for _, filename := range chatroom.ReportedPaths(job.finalText, run.SessionID, agent.ArtifactDir) {
			format := chatroom.ReportedFormat(filename)
			var ref chatroom.DeliveryRef
			err := ctx.Err()
			if err == nil {
				switch {
				case format == "":
					err = errors.New("不支持的交付文件格式")
				default:
					ref, err = files.InspectReportedDelivery(root, run.SessionID, filename, format, job.before)
				}
			}
			if err != nil {
				job.turn.ReportedFiles = append(job.turn.ReportedFiles, chatroom.ReportedFile{Path: filename, Error: err.Error()})
				continue
			}
			refs = append(refs, ref)
		}
		return refs, nil
	}
	specs := slices.Clone(node.Outputs)
	if len(specs) == 0 && node.DeliveryMode != "chat" {
		after, err := files.SnapshotMember(root, run.SessionID, agent.ArtifactDir, true)
		if err != nil {
			return nil, err
		}
		before := job.before
		var unreported []string
		for _, file := range after {
			if slices.Contains(before, file) {
				continue
			}

			if !reportsFile(job.finalText, file) {
				unreported = append(unreported, file)
				continue
			}
			format := "stage-markdown"
			if strings.EqualFold(path.Ext(file), ".json") {
				format = "json"
			}
			specs = append(specs, chatroom.DeliverySpec{Path: file, Format: format})
		}
		if len(specs) == 0 && len(unreported) != 0 {
			return nil, fmt.Errorf("未收到这些新增文件的最终交付路径：%s", strings.Join(unreported, "、"))
		}
		if len(specs) == 0 && (node.DeliveryMode == "files" || strings.Contains(job.finalText, memberDirectory(run.SessionID, agent)+"/")) {
			return nil, errors.New("本轮要求或引用的交付文件未生成")
		}
	}
	refs := make([]chatroom.DeliveryRef, 0, len(specs))
	for _, spec := range specs {
		ref, err := files.InspectDelivery(root, run.SessionID, spec.Path, spec.Format)
		if err != nil {
			return nil, fmt.Errorf("交付 %s：%w", spec.Path, err)
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func reportsFile(text, file string) bool {
	// Match a complete path, including names with spaces. A substring such as
	// "result.md" inside "result.md.bak" does not designate the shorter file.
	if decoded, err := url.PathUnescape(text); err == nil {
		text = decoded
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")) == file || strings.Contains(line, "`"+file+"`") || strings.Contains(line, "("+file+")") || strings.Contains(line, "(<"+file+">)") {
			return true
		}
	}
	return false
}

func (s *RoomService) ArtifactAt(ctx context.Context, roomID, runID, turnID, filename string) (string, error) {
	room, err := s.config.Rooms.GetRoom(ctx, roomID)
	if err != nil {
		return "", err
	}
	run, err := s.config.Runs.GetRun(ctx, runID)
	if err != nil {
		return "", err
	}
	if run.RoomID != roomID || run.SessionID != room.ActiveSessionID {
		return "", chatroom.ErrNotFound
	}
	for _, turn := range run.Turns {
		if turn.ID != turnID || turn.Status != chatroom.TurnCompleted {
			continue
		}
		project, err := s.config.Projects.GetProject(ctx, room.ProjectID)
		if err != nil {
			return "", err
		}
		for _, ref := range turn.Deliveries {
			if filename == "" || ref.Path == filename {
				return s.config.Files.ReadDelivery(project.RootPath, run.SessionID, ref)
			}
		}
		if filename == "" {
			break
		}
		// Hydrate old excerpts before authorizing a path supplied by the UI.
		history, err := s.ListRuns(ctx, room.ID)
		if err != nil {
			return "", err
		}
		allowed := false
		var published []chatroom.DeliveryRef
		for _, graph := range history {
			for _, node := range graph.Turns {
				if graph.ID == run.ID && node.ID == turnID {
					for _, file := range node.ReportedFiles {
						if file.Path == filename && file.Error == "" {
							allowed = true
						}
					}
				}
				published = append(published, node.Deliveries...)
			}
		}
		if !allowed {
			break
		}
		agent, err := s.config.Rooms.GetRoomAgent(ctx, turn.AgentID)
		if err != nil {
			return "", err
		}
		if agent.RoomID != room.ID || len(chatroom.ReportedPaths(filename, run.SessionID, agent.ArtifactDir)) != 1 || chatroom.ReportedFormat(filename) == "" {
			break
		}
		return s.config.Files.ReadCurrentDelivery(project.RootPath, run.SessionID, filename, published)
	}
	return "", chatroom.ErrNotFound
}
