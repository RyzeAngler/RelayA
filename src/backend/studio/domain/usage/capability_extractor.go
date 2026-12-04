package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

// ExtractCapability counts completed tool steps; cumulative provider usage is
// accounted separately, never inferred from text size or tool output length.
func ExtractCapability(event agentruntime.NormalizedStreamEvent) (CapabilityUsageItem, bool, error) {
	if event.Type != agentruntime.ToolStep {
		return CapabilityUsageItem{}, false, nil
	}
	allowed := map[string]bool{"tool": true, "mcp": true, "skill": true, "rule": true}
	if !allowed[event.CapabilityKind] || event.Name == "" {
		return CapabilityUsageItem{}, false, nil
	}
	var raw map[string]any
	if len(event.RawJSON) > 0 {
		if err := json.Unmarshal(event.RawJSON, &raw); err != nil {
			return CapabilityUsageItem{}, false, err
		}
	}
	kind, _ := raw["type"].(string)
	if kind == "item.started" || kind == "item.updated" {
		return CapabilityUsageItem{}, false, nil
	}
	step := object(raw["step_update"])
	if state, _ := step["state"].(string); state == "ACTIVE" {
		return CapabilityUsageItem{}, false, nil
	}
	item := object(raw["item"])
	id, _ := item["id"].(string)
	if index, ok := step["step_index"].(float64); ok {
		id = fmt.Sprint(index)
	}
	if !capabilityIdentifier(id) {
		sum := sha256.Sum256(append([]byte(event.CapabilityKind+"\x00"+event.Name+"\x00"), event.RawJSON...))
		id = hex.EncodeToString(sum[:])
	}
	namespace, name := "", event.Name
	// Codex uses the complete shell command as the live display label. The
	// accounting dimension is the item type, even for a single-word command.
	itemType, _ := item["type"].(string)
	if itemType == "commandExecution" || itemType == "command_execution" {
		name = "commandExecution"
	} else if !capabilityIdentifier(name) {
		name = event.CapabilityKind
	}
	if event.CapabilityKind == "mcp" {
		if parts := strings.SplitN(name, "__", 3); len(parts) == 3 && parts[0] == "mcp" && parts[1] != "" && parts[2] != "" {
			namespace, name = parts[1], parts[2]
		} else if split := strings.IndexAny(name, "/:"); split > 0 {
			namespace, name = name[:split], name[split+1:]
		}
	}
	duration := int64(0)
	if seconds, ok := step["duration_seconds"].(float64); ok && seconds > 0 {
		duration = int64(seconds * 1000)
	}
	return CapabilityUsageItem{ID: id, CapabilityKind: event.CapabilityKind, ServerOrNamespace: namespace, Name: name, CallCount: 1, DurationMS: duration}, true, nil
}

// Tool, skill, rule and MCP identifiers may include a namespace separator.
// Free-form display strings can include tool arguments or a whole document.
func capabilityIdentifier(value string) bool {
	if value == "" || len(value) > 256 {
		return false
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.:/", r) {
			return false
		}
	}
	return true
}
