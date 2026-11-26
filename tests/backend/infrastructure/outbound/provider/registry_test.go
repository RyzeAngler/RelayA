package provider_test

import (
	"context"
	"testing"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/provider"
)

type customTestDriver struct{}

func (customTestDriver) Provider() agent.Provider { return agent.Provider("custom-cli") }
func (customTestDriver) ExternalType() string     { return "custom" }
func (customTestDriver) DefaultCommand() string   { return "nonexistent-custom-agent-binary" }
func (customTestDriver) Capabilities() agent.Capabilities {
	return agent.Capabilities{Start: true, Cancel: true}
}
func (customTestDriver) StartInvocation(_ application.ExecutionJob, sessionID identity.SessionID) provider.Invocation {
	return provider.Invocation{ProviderSessionID: string(sessionID), Args: []string{"run"}}
}
func (customTestDriver) ResumeInvocation(_ application.ExecutionJob, session agent.Session) provider.Invocation {
	return provider.Invocation{ProviderSessionID: session.ProviderSessionID, Args: []string{"resume"}}
}
func (customTestDriver) ParseLine([]byte) provider.ParsedLine {
	return provider.ParsedLine{FinalOutput: "ok", Terminal: true}
}

func TestProviderRegistrySupportsCustomDriverRegistration(t *testing.T) {
	registry := provider.DefaultRegistry()
	registry.Register(customTestDriver{})

	runner := provider.NewCommandRunnerWithRegistry(registry)
	caps, err := runner.Capabilities(agent.Provider("custom-cli"))
	if err != nil {
		t.Fatalf("Capabilities(custom-cli): %v", err)
	}
	if !caps.Start || !caps.Cancel || caps.Resume {
		t.Fatalf("Capabilities = %+v, want Start+Cancel only", caps)
	}

	detector := provider.CommandDetector{
		Adapter:  runner,
		Registry: registry,
	}
	results, err := detector.Detect(context.Background(), []string{"custom"})
	if err != nil {
		t.Fatalf("Detect(custom): %v", err)
	}
	if len(results) != 1 || results[0].AgentType != "custom" || results[0].Detected {
		t.Fatalf("Detect(custom) = %+v, want single offline custom result", results)
	}
}
