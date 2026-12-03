package drivers

import (
	"encoding/json"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func capabilityKind(name string) string {
	name = strings.ToLower(name)
	for _, kind := range []string{"mcp", "skill", "rule"} {
		if strings.Contains(name, kind) {
			return kind
		}
	}
	return "tool"
}

func publishCapabilityEvent(name string, raw json.RawMessage, stream *turnStream) error {
	for _, kind := range []string{"tool", "mcp", "skill", "rule"} {
		if strings.Contains(strings.ToLower(name), kind) {
			return stream.publish(agentruntime.NormalizedStreamEvent{
				Type: agentruntime.ToolStep, CapabilityKind: capabilityKind(name), Name: name, RawJSON: raw,
			})
		}
	}
	return nil
}

// Only explicit editing tool parameters are treated as touched files. Other
// tools remain available verbatim in RawJSON for later provider-specific use.
func touchedFiles(name string, parameters json.RawMessage) []string {
	editing := false
	for _, verb := range []string{"write", "edit", "patch", "create", "delete", "move", "replace"} {
		editing = editing || strings.Contains(strings.ToLower(name), verb)
	}
	if !editing {
		return nil
	}
	var encoded string
	if json.Unmarshal(parameters, &encoded) == nil {
		parameters = json.RawMessage(encoded)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(parameters, &fields) != nil {
		return nil
	}
	files := []string{}
	for _, key := range []string{"path", "file_path", "target_file", "AbsolutePath", "TargetFile", "FilePath"} {
		var path string
		if json.Unmarshal(fields[key], &path) == nil && path != "" {
			files = append(files, path)
		}
	}
	return files
}
