package provider

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
)

type CommandDetector struct {
	Timeout      time.Duration
	Adapter      ProviderCapabilityAdapter
	Registry     *Registry
	CommandPaths map[string]string
}

// ProviderCapabilityAdapter is the formal capability boundary for installed
// provider adapters. Detection persists only what this adapter declares; the
// database does not infer capabilities from a provider name.
type ProviderCapabilityAdapter interface {
	Capabilities(agent.Provider) (agent.Capabilities, error)
}

func (d CommandDetector) registry() *Registry {
	if d.Registry != nil {
		return d.Registry
	}
	return DefaultRegistry()
}

func (d CommandDetector) Detect(ctx context.Context, agentTypes []string) ([]application.DetectionResult, error) {
	if d.Adapter == nil {
		return nil, errors.New("provider capability adapter is required")
	}
	registry := d.registry()
	if len(agentTypes) == 0 {
		agentTypes = registry.ExternalTypes()
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	results := make([]application.DetectionResult, 0, len(agentTypes))
	for _, agentType := range agentTypes {
		driver, ok := registry.LookupByExternalType(agentType)
		if !ok {
			return nil, fmt.Errorf("unsupported agent type %q: %w", agentType, application.ErrInvalidArgument)
		}
		capabilities, err := d.Adapter.Capabilities(driver.Provider())
		if err != nil {
			return nil, fmt.Errorf("resolve %s capabilities: %w", agentType, err)
		}
		commandName := d.commandPath(driver)
		started := time.Now()
		path, err := resolveCommandPath(commandName)
		if err != nil {
			message := fmt.Sprintf("provider command %q is unavailable: %v", commandName, err)
			results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", Capabilities: agent.Capabilities{}, Error: &message})
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		command := exec.CommandContext(probeCtx, path, "--version")
		command.Env = processenv.WithoutManagementTokens(nil)
		output, probeErr := runProbe(probeCtx, command)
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

func (d CommandDetector) commandPath(driver Driver) string {
	if d.CommandPaths != nil {
		if command := strings.TrimSpace(d.CommandPaths[driver.ExternalType()]); command != "" {
			return command
		}
	}
	if cmd := strings.TrimSpace(driver.DefaultCommand()); cmd != "" {
		return cmd
	}
	return driver.ExternalType()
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

var _ application.AgentDetector = CommandDetector{}
