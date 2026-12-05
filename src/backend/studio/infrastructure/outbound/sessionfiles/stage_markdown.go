package sessionfiles

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

var stageParser = goldmark.DefaultParser()

// validateStage uses the parsed document tree, so heading-like text inside code,
// block quotes and nested lists cannot create contract sections.
func validateStage(data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("第 1 行：阶段文档必须是 UTF-8")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	lines := strings.Split(string(data), "\n")
	if !strings.HasPrefix(lines[0], "# ") || strings.TrimSpace(lines[0][2:]) == "" {
		return fmt.Errorf("第 1 行：需要 # 业务标题")
	}
	starts := []int{0}
	for i, b := range data {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	for _, placeholder := range strings.Split(chatroom.StageDeliveryTemplate, "\n") {
		i := strings.Index(placeholder, "<")
		if i < 0 {
			continue
		}
		if pos := bytes.Index(data, []byte(placeholder[i:])); pos >= 0 {
			return fmt.Errorf("第 %d 行：请替换模板占位文字", sort.SearchInts(starts, pos+1))
		}
	}
	root := stageParser.Parse(text.NewReader(data))
	sections := chatroom.StageSections()
	next, previousLine, bodySeen := 0, 1, false
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		h, isHeading := n.(*ast.Heading)
		if !isHeading || h.Level > 2 {
			if next == 0 {
				return fmt.Errorf("第 %d 行：标题后需要 ## %s", previousLine+1, sections[0])
			}
			if !isHeading && contentBlock(n, data) {
				bodySeen = true
			}
			continue
		}
		if h.Lines().Len() == 0 {
			return fmt.Errorf("第 %d 行：空标题", previousLine+1)
		}
		line := sort.SearchInts(starts, h.Lines().At(0).Start+1)
		if line < len(lines) && strings.TrimSpace(lines[line]) != "" || line > 1 && strings.TrimSpace(lines[line-2]) != "" {
			return fmt.Errorf("第 %d 行：标题与相邻内容之间需要空行", line)
		}
		if h.Level == 1 && line == 1 {
			continue
		}
		if next > 0 && !bodySeen {
			return fmt.Errorf("第 %d 行：章节内容为空", previousLine)
		}
		if h.Level != 2 || next == len(sections) || strings.TrimSpace(lines[line-1]) != "## "+sections[next] {
			return fmt.Errorf("第 %d 行：章节标题无效、重复或顺序错误", line)
		}
		previousLine, next, bodySeen = line, next+1, false
	}
	if next < len(sections)-1 {
		return fmt.Errorf("第 %d 行：缺少 ## %s", len(lines), sections[next])
	}
	if !bodySeen {
		return fmt.Errorf("第 %d 行：章节内容为空", previousLine)
	}
	return nil
}

func contentBlock(n ast.Node, data []byte) bool {
	switch n.Kind() {
	case ast.KindFencedCodeBlock, ast.KindCodeBlock:
		return len(bytes.TrimSpace(n.Lines().Value(data))) > 0
	case ast.KindHTMLBlock, ast.KindThematicBreak:
		return false
	}
	return len(bytes.TrimSpace(n.Text(data))) > 0
}
