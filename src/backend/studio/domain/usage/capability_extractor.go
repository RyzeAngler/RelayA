package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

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
	id, _ := object(raw["item"])["id"].(string)
	if index, ok := step["step_index"]; ok {
		id = fmt.Sprint(index)
	}
	if id == "" {
		sum := sha256.Sum256(append([]byte(event.CapabilityKind+"\x00"+event.Name+"\x00"), event.RawJSON...))
		id = hex.EncodeToString(sum[:])
	}
	namespace, name := "", event.Name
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
