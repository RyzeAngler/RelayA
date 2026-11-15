package provider

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
)

type CommandDetector struct {
	Timeout      time.Duration
	Adapter      ProviderCapabilityAdapter
	CommandPaths map[string]string
}

// ProviderCapabilityAdapter is the formal capability boundary for installed
// provider adapters. Detection persists only what this adapter declares; the
// database does not infer capabilities from a provider name.
type ProviderCapabilityAdapter interface {
	Capabilities(agent.Provider) (agent.Capabilities, error)
}

func (d CommandDetector) Detect(ctx context.Context, agentTypes []string) ([]application.DetectionResult, error) {
	if d.Adapter == nil {
		return nil, errors.New("provider capability adapter is required")
	}
	if len(agentTypes) == 0 {
		agentTypes = []string{"codex", "claude"}
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	results := make([]application.DetectionResult, 0, len(agentTypes))
	for _, agentType := range agentTypes {
		providerType, err := providerForAgentType(agentType)
		if err != nil {
			return nil, err
		}
		capabilities, err := d.Adapter.Capabilities(providerType)
		if err != nil {
			return nil, fmt.Errorf("resolve %s capabilities: %w", agentType, err)
		}
		commandName := d.commandPath(agentType)
		started := time.Now()
		path, err := resolveCommandPath(commandName)
		if err != nil {
			message := fmt.Sprintf("provider command %q is unavailable: %v", commandName, err)
			results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", Capabilities: agent.Capabilities{}, Error: &message})
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		output, probeErr := exec.CommandContext(probeCtx, path, "--version").CombinedOutput()
		cancel()
		latency := int(time.Since(started).Milliseconds())
		if probeErr != nil {
			if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
				message := "version probe timed out"
				results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", ProbeLatencyMS: latency, Command: path, Capabilities: agent.Capabilities{}, Error: &message})
				continue
			}
			message := strings.TrimSpace(string(output))
			if message == "" {
				message = probeErr.Error()
			}
			results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", ProbeLatencyMS: latency, Command: path, Capabilities: agent.Capabilities{}, Error: &message})
			continue
		}
		version := strings.TrimSpace(string(output))
		if newline := strings.IndexByte(version, '\n'); newline >= 0 {
			version = version[:newline]
		}
		if version == "" {
			message := "version probe returned empty output"
			results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", ProbeLatencyMS: latency, Command: path, Capabilities: agent.Capabilities{}, Error: &message})
			continue
		}
		results = append(results, application.DetectionResult{AgentType: agentType, Detected: true, Version: version, Status: "online", ProbeLatencyMS: latency, Command: path, Capabilities: capabilities})
	}
	return results, nil
}

func (d CommandDetector) commandPath(agentType string) string {
	if d.CommandPaths != nil {
		if command := strings.TrimSpace(d.CommandPaths[agentType]); command != "" {
			return command
		}
	}
	return agentType
}

func resolveCommandPath(command string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("provider command is empty")
	}
	resolved, err := exec.LookPath(command)
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("resolve absolute provider command path: %w", err)
	}
	return absolute, nil
}

func providerForAgentType(agentType string) (agent.Provider, error) {
	switch agentType {
	case "codex":
		return agent.ProviderCodex, nil
	case "claude":
		return agent.ProviderClaudeCode, nil
	default:
		return "", fmt.Errorf("unsupported agent type %q: %w", agentType, application.ErrInvalidArgument)
	}
}

var _ application.AgentDetector = CommandDetector{}
