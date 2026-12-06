package application

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// InputParser turns explicit addresses into independent tasks or a handoff.
// A host can supply the same RunSpec when the user's routing is ambiguous.
type InputParser struct{}
type TurnSpec struct {
	AgentID, Task string
	After         []int // indices into RunSpec.Turns
	Inputs        []string
	Outputs       []chatroom.DeliverySpec
}
type RunSpec struct{ Turns []TurnSpec }

func (InputParser) Parse(room chatroom.Room, members []chatroom.RoomAgent, request PostMessageRequest) (RunSpec, error) {
	var spec RunSpec
	if len(members) == 0 {
		return spec, fmt.Errorf("%w: 房间还没有可接收消息的成员", chatroom.ErrInvalidArgument)
	}
	if len(request.AgentIDs) > 0 || request.MentionAll {
		if strings.TrimSpace(request.ContentMarkdown) == "" {
			return spec, fmt.Errorf("%w: message content required", chatroom.ErrInvalidArgument)
		}
		wanted := map[string]bool{}
		for _, id := range request.AgentIDs {
			wanted[id] = true
		}
		for _, member := range members {
			if request.MentionAll || wanted[member.ID] {
				spec.Turns = append(spec.Turns, TurnSpec{AgentID: member.ID, Task: request.ContentMarkdown})
				delete(wanted, member.ID)
			}
		}
		if len(wanted) > 0 {
			return RunSpec{}, fmt.Errorf("%w: addressed agent is not in this room", chatroom.ErrInvalidArgument)
		}
		return spec, nil
	}
	mentions, body, err := parseMentions(request.ContentMarkdown, request.Mentions, members)
	if err != nil {
		return spec, err
	}
	if room.AlwaysUseHost || request.TemporaryHostAgentID != "" {
		return spec, ErrHostRequired
	}
	if len(members) == 1 {
		if slices.ContainsFunc(mentions, func(m MentionToken) bool { return !m.InLeadingPrefix }) {
			body = displayMentionText(request.ContentMarkdown, mentions)
		}
		return RunSpec{[]TurnSpec{{AgentID: members[0].ID, Task: body}}}, nil
	}
	if len(mentions) == 0 {
		return spec, ErrHostRequired
	}
	if !slices.ContainsFunc(mentions, func(m MentionToken) bool { return !m.InLeadingPrefix }) {
		seen := map[string]bool{}
		for _, m := range mentions {
			if !seen[m.AgentID] {
				seen[m.AgentID] = true
				spec.Turns = append(spec.Turns, TurnSpec{AgentID: m.AgentID, Task: body})
			}
		}
		return spec, nil
	}
	if first, second, ok := handoffTasks(request.ContentMarkdown); ok && len(mentions) == 2 {
		return RunSpec{[]TurnSpec{{AgentID: mentions[0].AgentID, Task: first}, {AgentID: mentions[1].AgentID, Task: second, After: []int{0}}}}, nil
	}
	return spec, ErrHostRequired
}

func (s RunSpec) materialize(run chatroom.Run, members []chatroom.RoomAgent, request PostMessageRequest) (chatroom.Run, error) {
	roster := map[string]chatroom.RoomAgent{}
	for _, m := range members {
		roster[m.ID] = m
	}
	feeds := map[int]bool{}
	for _, t := range s.Turns {
		for _, dep := range t.After {
			feeds[dep] = true
		}
	}
	mode := request.DeliveryMode
	switch mode {
	case "":
		mode = "auto"
	case "auto", "chat", "files":
	default:
		return run, fmt.Errorf("%w: unknown delivery mode", chatroom.ErrInvalidArgument)
	}
	if mode == "chat" && (len(feeds) > 0 || len(request.Outputs) > 0) {
		return run, fmt.Errorf("%w: 文件交接需要交付文件", chatroom.ErrInvalidArgument)
	}
	reserved := map[string]bool{}
	ids := make([]string, len(s.Turns))
	for i := range ids {
		ids[i] = uuid.NewSHA1(uuid.NameSpaceURL, []byte(fmt.Sprintf("%s/%d", run.ID, i))).String()
	}
	for i, task := range s.Turns {
		m, ok := roster[task.AgentID]
		if !ok || strings.TrimSpace(task.Task) == "" {
			return run, fmt.Errorf("%w: 无效的分工或成员", chatroom.ErrInvalidArgument)
		}
		turn := chatroom.Turn{ID: ids[i], RunID: run.ID, MessageID: uuid.NewSHA1(uuid.NameSpaceURL, []byte("reply/"+ids[i])).String(), Title: m.DisplayName, Task: task.Task, AgentID: m.ID, Status: chatroom.TurnPending, DeliveryMode: mode, InputFiles: slices.Clone(task.Inputs)}
		// A native viewer waits for turn/start using its submitting RPC key.
		if len(request.AgentIDs) == 1 && !request.MentionAll {
			turn.SubmissionID = request.ClientSubmissionID
		}
		folder := memberDirectory(run.SessionID, m)
		for _, input := range task.Inputs {
			if !validRelativeFile(input) {
				return run, fmt.Errorf("%w: invalid input path %q", chatroom.ErrInvalidArgument, input)
			}
		}
		specs := task.Outputs
		if !feeds[i] && len(request.Outputs) > 0 {
			specs = request.Outputs
		}
		for _, out := range specs {
			if mode == "chat" || !validRelativeFile(out.Path) || out.Path != path.Base(out.Path) || strings.HasPrefix(out.Path, ".") {
				return run, fmt.Errorf("%w: 请填写成员目录内的文件名", chatroom.ErrInvalidArgument)
			}
			if out.Format == "" {
				out.Format = "stage-markdown"
			}
			ext := strings.ToLower(path.Ext(out.Path))
			if out.Format != "raw" && !(out.Format == "json" && ext == ".json") && !(out.Format == "stage-markdown" && ext == ".md") {
				return run, fmt.Errorf("%w: invalid output format %q", chatroom.ErrInvalidArgument, out.Format)
			}
			out.Path = path.Join(folder, out.Path)
			key := strings.ToLower(out.Path)
			if reserved[key] {
				return run, fmt.Errorf("%w: duplicate output path %s", chatroom.ErrInvalidArgument, out.Path)
			}
			reserved[key] = true
			turn.Outputs = append(turn.Outputs, out)
		}
		if len(turn.Outputs) == 0 && (len(feeds) > 0 || mode == "files") {
			// Include the run identity so repeated tasks cannot overwrite prior deliveries.
			file := taskFile(folder, task.Task, reserved)
			file = strings.TrimSuffix(file, ".md") + "-" + ids[i][:8] + ".md"
			turn.Outputs = []chatroom.DeliverySpec{{Path: file, Format: "stage-markdown"}}
		}
		if len(turn.Outputs) > 0 {
			turn.DeliveryMode = "files"
			turn.OutputFile = turn.Outputs[0].Path
		}
		run.Turns = append(run.Turns, turn)
	}
	run.Edges = []chatroom.TurnEdge{}
	for i, task := range s.Turns {
		for _, j := range task.After {
			if j < 0 || j >= len(ids) {
				return run, fmt.Errorf("%w: unknown prerequisite", chatroom.ErrInvalidArgument)
			}
			run.Edges = append(run.Edges, chatroom.TurnEdge{FromTurnID: ids[j], ToTurnID: ids[i]})
			for _, output := range run.Turns[j].Outputs {
				run.Turns[i].InputFiles = mergeStrings(run.Turns[i].InputFiles, []string{output.Path})
			}
		}
	}
	return run, run.Validate()
}
func validRelativeFile(file string) bool {
	return file != "" && file != "." && file != ".." && !strings.HasPrefix(file, "../") && !path.IsAbs(file) && path.Clean(file) == file && !strings.ContainsAny(file, "\\:\x00\r\n")
}
