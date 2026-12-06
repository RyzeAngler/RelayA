package application

import (
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const dispatchInstructions = `根据用户原话给成员分工。只返回一个 JSON 对象，含 summary 和 work 数组。每项填写 member（所给成员名）、task（可直接交给成员的业务指令）、after（依赖前面哪几项，从 1 开始，独立工作填空数组）。如需文件交接，可用 filename 指定一个业务文件名，format 填 stage-markdown、raw 或 json；已存在且与任务相关的项目文件可在 inputs 数组列出。问答可以省略 filename。请勿要求成员填写任何内部标识或机器回执。`

type memberAssignment struct {
	Member   string   `json:"member"`
	Task     string   `json:"task"`
	After    []int    `json:"after"`
	Filename string   `json:"filename"`
	Format   string   `json:"format"`
	Inputs   []string `json:"inputs"`
}

func decodeMemberWork(data string, members []chatroom.RoomAgent) (RunSpec, error) {
	var work struct {
		Summary string             `json:"summary"`
		Work    []memberAssignment `json:"work"`
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&work); err != nil {
		return RunSpec{}, err
	}
	if !errors.Is(dec.Decode(new(any)), io.EOF) || strings.TrimSpace(work.Summary) == "" || len(work.Work) == 0 {
		return RunSpec{}, errors.New("需要完整的分工与摘要")
	}
	byName := map[string]chatroom.RoomAgent{}
	for _, a := range members {
		byName[a.ArtifactDir] = a
	}
	spec := RunSpec{}
	for i, item := range work.Work {
		a, ok := byName[item.Member]
		if !ok || strings.TrimSpace(item.Task) == "" {
			return RunSpec{}, errors.New("成员名或工作说明无效")
		}
		turn := TurnSpec{Task: item.Task, AgentID: a.ID, Inputs: item.Inputs}
		for _, dep := range item.After {
			if dep < 1 || dep > i {
				return RunSpec{}, errors.New("依赖序号必须指向之前的工作")
			}
			turn.After = append(turn.After, dep-1)
		}
		if item.Filename != "" {
			if path.Base(item.Filename) != item.Filename || strings.HasPrefix(item.Filename, ".") || strings.ContainsAny(item.Filename, "\\:\r\n") {
				return RunSpec{}, errors.New("请使用成员目录内的文件名")
			}
			turn.Outputs = []chatroom.DeliverySpec{{Path: item.Filename, Format: item.Format}}
		}
		spec.Turns = append(spec.Turns, turn)
	}
	return spec, nil
}
