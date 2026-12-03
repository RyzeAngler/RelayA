package projectregister

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

const trustedValue = `"trusted"`

type projectConfig struct {
	Projects map[string]struct {
		TrustLevel string `toml:"trust_level"`
	} `toml:"projects"`
}

type sourceEdit struct {
	start, end int
	text       string
}

func upsertTrust(data []byte, root string) ([]byte, error) {
	var old projectConfig
	if err := toml.Unmarshal(data, &old); err != nil {
		return nil, fmt.Errorf("parse existing TOML: %w", err)
	}
	if old.Projects[root].TrustLevel == "trusted" {
		return nil, nil
	}
	key, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	quoted := strings.ReplaceAll(string(key), "\x7f", `\u007f`)
	edit, err := findTrustEdit(data, []string{"projects", root}, quoted)
	if err != nil {
		return nil, err
	}
	updated := append(bytes.Clone(data[:edit.start]), edit.text...)
	updated = append(updated, data[edit.end:]...)
	var verified projectConfig
	if err := toml.Unmarshal(updated, &verified); err != nil {
		return nil, fmt.Errorf("cannot preserve project configuration layout: %w", err)
	}
	if verified.Projects[root].TrustLevel != "trusted" {
		return nil, errors.New("updated TOML does not trust the exact project directory")
	}
	return updated, nil
}

func findTrustEdit(data []byte, project []string, quoted string) (sourceEdit, error) {
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	var parser unstable.Parser
	parser.Reset(data)
	var table []string
	var insertion *sourceEdit
	for parser.NextExpression() {
		node := parser.Expression()
		keys := tomlKeys(node)
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			table = keys
			if node.Kind == unstable.Table && slices.Equal(table, project) {
				pos := afterTOMLLine(data, lastKeyEnd(node))
				insertion = &sourceEdit{pos, pos, leadingLine(data, pos, newline) + "trust_level = " + trustedValue + newline}
			}
		case unstable.KeyValue:
			path := append(slices.Clone(table), keys...)
			if edit := editValue(node.Value(), path, project, quoted); edit != nil {
				return *edit, nil
			}
			if hasPrefix(path, project) && len(path) > len(project) && insertion == nil {
				pos := int(node.Raw.Offset)
				key := "projects." + quoted + ".trust_level"
				if len(table) == 1 {
					key = quoted + ".trust_level"
				}
				if len(table) < len(project) {
					pos = bytes.LastIndexByte(data[:pos], '\n') + 1
					insertion = &sourceEdit{pos, pos, key + " = " + trustedValue + newline}
				}
			}
		}
	}
	if err := parser.Error(); err != nil {
		return sourceEdit{}, err
	}
	if insertion != nil {
		return *insertion, nil
	}
	end := len(data)
	return sourceEdit{end, end, leadingLine(data, end, newline) + newline + "[projects." + quoted + "]" + newline + "trust_level = " + trustedValue + newline}, nil
}

func editValue(node *unstable.Node, path, project []string, quoted string) *sourceEdit {
	if len(path) == len(project)+1 && hasPrefix(path, project) && path[len(project)] == "trust_level" {
		return &sourceEdit{int(node.Raw.Offset), int(node.Raw.Offset + node.Raw.Length), trustedValue}
	}
	if node.Kind != unstable.InlineTable || !hasPrefix(project, path) {
		return nil
	}
	children := node.Children()
	hasChild := false
	for children.Next() {
		hasChild = true
		entry := children.Node()
		if edit := editValue(entry.Value(), append(slices.Clone(path), tomlKeys(entry)...), project, quoted); edit != nil {
			return edit
		}
	}
	pos := int(node.Raw.Offset + node.Raw.Length)
	value := "trust_level = " + trustedValue
	if len(path) < len(project) {
		value = quoted + "." + value
	}
	if hasChild {
		value += ", "
	}
	return &sourceEdit{pos, pos, value}
}

func tomlKeys(node *unstable.Node) []string {
	var result []string
	keys := node.Key()
	for keys.Next() {
		result = append(result, string(keys.Node().Data))
	}
	return result
}

func hasPrefix(path, prefix []string) bool {
	return len(path) >= len(prefix) && slices.Equal(path[:len(prefix)], prefix)
}

func lastKeyEnd(node *unstable.Node) int {
	var end uint32
	keys := node.Key()
	for keys.Next() {
		raw := keys.Node().Raw
		end = raw.Offset + raw.Length
	}
	return int(end)
}

func afterTOMLLine(data []byte, offset int) int {
	if newline := bytes.IndexByte(data[offset:], '\n'); newline >= 0 {
		return offset + newline + 1
	}
	return len(data)
}

func leadingLine(data []byte, pos int, newline string) string {
	if pos > 0 && data[pos-1] != '\n' {
		return newline
	}
	return ""
}
