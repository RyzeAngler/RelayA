package application

import (
	"errors"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestInputParserRoutes(t *testing.T) {
	room := chatroom.Room{}
	members := []chatroom.RoomAgent{{ID: "a", DisplayName: "Codex"}, {ID: "b", DisplayName: "Antigravity"}}
	for _, test := range []struct {
		name, text             string
		memberCount, nodeCount int
		direct                 bool
	}{
		{"only member", "整理项目能力", 1, 1, true},
		{"only member quoted", "🐱 回复 @{a:Codex} 的问题", 1, 1, true},
		{"explicit", "@{b:Antigravity} 核验", 2, 1, true},
		{"parallel", "@{a:Codex} @{b:Antigravity} 分别检查", 2, 2, false},
		{"ambiguous", "帮我看看这个项目", 2, 0, false},
		{"mention in prose", "整理 @{a:Codex} 的结果", 2, 0, false},
		{"conditional handoff", "让 @{a:Codex} 整理，如果成功，再交给 @{b:Antigravity} 核验", 2, 0, false},
		{"negated handoff", "让 @{a:Codex} 整理，不要再交给 @{b:Antigravity} 核验", 2, 0, false},
		{"out of order", "不要让 @{a:Codex} 整理，再交给 @{b:Antigravity} 核验", 2, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			roster := members[:test.memberCount]
			spec, err := (InputParser{}).Parse(room, roster, PostMessageRequest{ContentMarkdown: test.text})
			if test.nodeCount == 0 && !errors.Is(err, ErrHostRequired) || test.nodeCount > 0 && err != nil || len(spec.Turns) != test.nodeCount {
				t.Fatalf("turns=%v,err=%v", spec, err)
			}
			if test.name == "only member quoted" && spec.Turns[0].Task != "🐱 回复 @Codex 的问题" {
				t.Fatalf("incorrect mention rendering: %q", spec.Turns[0].Task)
			}
		})
	}
}
