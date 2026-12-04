package chatroom

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var planIdentifier = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidatePlanNodes checks the graph before a host response or user edit is
// accepted. Rework policies reference ancestors but are not dependency edges.
func ValidatePlanNodes(sessionID string, nodes []PlanNode, agents []RoomAgent, maxHandoffHops int) error {
	if !planIdentifier.MatchString(sessionID) || len(nodes) == 0 || maxHandoffHops < 0 {
		return fmt.Errorf("%w: invalid session, empty graph or negative handoff limit", ErrInvalidArgument)
	}
	members := make(map[string]RoomAgent, len(agents))
	for _, agent := range agents {
		members[agent.ID] = agent
	}
	byID := make(map[string]PlanNode, len(nodes))
	outputs := make(map[string]string, len(nodes))
	sessionDirectory := path.Join("docs", ".suxuan", sessionID)
	for _, node := range nodes {
		if _, exists := byID[node.ID]; exists || !planIdentifier.MatchString(node.ID) {
			return fmt.Errorf("%w: duplicate or invalid node id %q", ErrInvalidArgument, node.ID)
		}
		member, found := members[node.AgentID]
		if !found || strings.TrimSpace(node.Task) == "" || strings.TrimSpace(node.Title) == "" {
			return fmt.Errorf("%w: missing member, task or title on node %q", ErrInvalidArgument, node.ID)
		}
		switch node.Role {
		case "analyst", "verifier", "summarizer", "developer":
		default:
			return fmt.Errorf("%w: invalid role %q on node %q", ErrInvalidArgument, node.Role, node.ID)
		}
		if IsFileSession(sessionID) {
			if err := validateMemberOutputs(sessionDirectory, member, node, outputs); err != nil {
				return err
			}
		} else {
			outputKey := strings.ToLower(node.OutputFile)
			if !validPlanPath(node.OutputFile) || path.Dir(node.OutputFile) != sessionDirectory || path.Ext(node.OutputFile) != ".md" || outputs[outputKey] != "" {
				return fmt.Errorf("%w: invalid or duplicate output path on node %q", ErrInvalidArgument, node.ID)
			}
			outputs[outputKey] = node.ID
		}
		for _, input := range node.InputFiles {
			if !validPlanPath(input) {
				return fmt.Errorf("%w: invalid input path %q on node %q", ErrInvalidArgument, input, node.ID)
			}
		}
		byID[node.ID] = node
	}
	return validateDependencies(nodes, byID, outputs, maxHandoffHops, !IsFileSession(sessionID))
}

func validPlanPath(value string) bool {
	return value != "" && value != "." && value != ".." && path.Clean(value) == value && !path.IsAbs(value) &&
		!strings.HasPrefix(value, "../") && !strings.ContainsAny(value, "\\:\x00\r\n")
}

func validateDependencies(nodes []PlanNode, byID map[string]PlanNode, outputs map[string]string, maxHandoffHops int, legacy bool) error {
	// Peel off nodes with no remaining prerequisites. This also handles long
	// dependency chains without storing a transitive closure per node.
	remaining := make(map[string]int, len(nodes))
	waiting := make(map[string][]string, len(nodes))
	var ready []string
	for _, node := range nodes {
		direct := make(map[string]bool, len(node.DependsOn))
		for _, id := range node.DependsOn {
			if _, exists := byID[id]; !exists || direct[id] {
				return fmt.Errorf("%w: missing or duplicate dependency %q on node %q", ErrInvalidArgument, id, node.ID)
			}
			direct[id] = true
			waiting[id] = append(waiting[id], node.ID)
		}
		remaining[node.ID] = len(direct)
		if len(direct) == 0 {
			ready = append(ready, node.ID)
		}
	}
	for i := 0; i < len(ready); i++ {
		for _, consumer := range waiting[ready[i]] {
			remaining[consumer]--
			if remaining[consumer] == 0 {
				ready = append(ready, consumer)
			}
		}
	}
	if len(ready) != len(nodes) {
		return fmt.Errorf("%w: dependency cycle in plan", ErrInvalidArgument)
	}
	for _, node := range nodes {
		if err := validateNodeSources(node, byID, outputs, maxHandoffHops, legacy); err != nil {
			return err
		}
	}
	return nil
}

func validateNodeSources(node PlanNode, byID map[string]PlanNode, outputs map[string]string, maxHandoffHops int, legacy bool) error {
	required := make(map[string]bool)
	for _, input := range node.InputFiles {
		if producer := outputs[strings.ToLower(input)]; producer != "" {
			required[producer] = true
		}
	}
	if legacy && node.Role == "verifier" && len(node.DependsOn) > 0 && node.OnNeedsFix == nil {
		return fmt.Errorf("%w: verifier %q needs a rework policy", ErrInvalidArgument, node.ID)
	}
	if policy := node.OnNeedsFix; policy != nil {
		if policy.MaxRounds < 0 || policy.MaxRounds > maxHandoffHops {
			return fmt.Errorf("%w: invalid rework limit on node %q", ErrInvalidArgument, node.ID)
		}
		required[policy.ReturnToNodeID] = true
	}
	if len(required) == 0 {
		return nil
	}

	pending := append([]string(nil), node.DependsOn...)
	visited := make(map[string]bool)
	for len(pending) > 0 {
		last := len(pending) - 1
		dependency := pending[last]
		pending = pending[:last]
		if visited[dependency] {
			continue
		}
		visited[dependency] = true
		delete(required, dependency)
		if len(required) == 0 {
			return nil
		}
		pending = append(pending, byID[dependency].DependsOn...)
	}
	return fmt.Errorf("%w: node %q references an output or rework target outside its dependencies", ErrInvalidArgument, node.ID)
}

func validateMemberOutputs(sessionDir string, member RoomAgent, node PlanNode, paths map[string]string) error {
	folder := member.ArtifactDir
	if !validPlanPath(folder) || path.Base(folder) != folder || strings.HasPrefix(folder, ".") {
		return fmt.Errorf("%w: invalid member directory", ErrInvalidArgument)
	}
	switch node.DeliveryMode {
	case "", "auto", "chat", "files":
	default:
		return fmt.Errorf("%w: unknown delivery mode", ErrInvalidArgument)
	}
	specs := node.Outputs
	if len(specs) == 0 && node.OutputFile != "" {
		specs = []DeliverySpec{{Path: node.OutputFile, Format: node.OutputFormat}}
	}
	if node.DeliveryMode == "chat" && len(specs) > 0 || len(specs) > 0 && specs[0].Path != node.OutputFile {
		return fmt.Errorf("%w: inconsistent output contract", ErrInvalidArgument)
	}
	for _, spec := range specs {
		key := strings.ToLower(spec.Path)
		if !validPlanPath(spec.Path) || path.Dir(spec.Path) != path.Join(sessionDir, folder) || strings.HasPrefix(path.Base(spec.Path), ".") || paths[key] != "" {
			return fmt.Errorf("%w: invalid or duplicate delivery path %q", ErrInvalidArgument, spec.Path)
		}
		switch spec.Format {
		case "", "stage-markdown":
			if !strings.EqualFold(path.Ext(spec.Path), ".md") {
				return fmt.Errorf("%w: stage document requires .md", ErrInvalidArgument)
			}
		case "json":
			if !strings.EqualFold(path.Ext(spec.Path), ".json") {
				return fmt.Errorf("%w: JSON document requires .json", ErrInvalidArgument)
			}
		case "raw":
		default:
			return fmt.Errorf("%w: unknown output format %q", ErrInvalidArgument, spec.Format)
		}
		paths[key] = node.ID
	}
	return nil
}
