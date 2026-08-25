package provider

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
)

type CommandDetector struct {
	Timeout time.Duration
}

func (d CommandDetector) Detect(ctx context.Context, agentTypes []string) ([]application.DetectionResult, error) {
	if len(agentTypes) == 0 {
		agentTypes = []string{"codex", "claude"}
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	results := make([]application.DetectionResult, 0, len(agentTypes))
	for _, agentType := range agentTypes {
		commandName := agentType
		started := time.Now()
		path, err := exec.LookPath(commandName)
		if err != nil {
			message := "command not found"
			results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", Error: &message})
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		output, probeErr := exec.CommandContext(probeCtx, path, "--version").CombinedOutput()
		cancel()
		latency := int(time.Since(started).Milliseconds())
		if probeErr != nil {
			if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
				message := "version probe timed out"
				results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", ProbeLatencyMS: latency, Command: path, Error: &message})
				continue
			}
			message := strings.TrimSpace(string(output))
			if message == "" {
				message = probeErr.Error()
			}
			results = append(results, application.DetectionResult{AgentType: agentType, Detected: false, Status: "offline", ProbeLatencyMS: latency, Command: path, Error: &message})
			continue
		}
		version := strings.TrimSpace(string(output))
		if newline := strings.IndexByte(version, '\n'); newline >= 0 {
			version = version[:newline]
		}
		results = append(results, application.DetectionResult{AgentType: agentType, Detected: true, Version: version, Status: "online", ProbeLatencyMS: latency, Command: path})
	}
	return results, nil
}

var _ application.AgentDetector = CommandDetector{}
