package provider

import (
	"sync"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
)

// ParsedLine is the normalized output extracted from one provider JSONL event line.
type ParsedLine struct {
	ProviderSessionID string
	Progress          string
	FinalOutput       string
	Terminal          bool
	ErrorCode         string
	Error             string
}

// Invocation describes the CLI arguments and optional initial provider session ID
// needed to launch or resume one provider process.
type Invocation struct {
	ProviderSessionID string
	Args              []string
}

// Driver encapsulates CLI invocation and JSONL stream parsing for one agent
// provider so new providers can be registered without modifying CommandRunner
// or CommandDetector.
type Driver interface {
	Provider() agent.Provider
	ExternalType() string
	DefaultCommand() string
	Capabilities() agent.Capabilities
	StartInvocation(job application.ExecutionJob, sessionID identity.SessionID) Invocation
	ResumeInvocation(job application.ExecutionJob, session agent.Session) Invocation
	ParseLine(line []byte) ParsedLine
}

// Registry maps domain providers and external agent types to concrete Driver implementations.
type Registry struct {
	mu           sync.RWMutex
	byProvider   map[agent.Provider]Driver
	byExternal   map[string]Driver
	externalList []string
}

// NewRegistry creates a Registry populated with the supplied drivers.
func NewRegistry(drivers ...Driver) *Registry {
	registry := &Registry{
		byProvider: make(map[agent.Provider]Driver, len(drivers)),
		byExternal: make(map[string]Driver, len(drivers)),
	}
	for _, driver := range drivers {
		registry.Register(driver)
	}
	return registry
}

// DefaultRegistry returns a Registry containing the built-in Codex and Claude drivers.
func DefaultRegistry() *Registry {
	return NewRegistry(CodexDriver{}, ClaudeDriver{})
}

// Register adds or replaces a provider driver in the registry.
func (r *Registry) Register(driver Driver) {
	if driver == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	external := driver.ExternalType()
	if _, exists := r.byExternal[external]; !exists {
		r.externalList = append(r.externalList, external)
	}
	r.byProvider[driver.Provider()] = driver
	r.byExternal[external] = driver
}

// Lookup returns the driver registered for a domain provider.
func (r *Registry) Lookup(provider agent.Provider) (Driver, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	driver, ok := r.byProvider[provider]
	return driver, ok
}

// LookupByExternalType returns the driver registered for an external agent_type name.
func (r *Registry) LookupByExternalType(agentType string) (Driver, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	driver, ok := r.byExternal[agentType]
	return driver, ok
}

// ExternalTypes returns registered external agent types in registration order.
func (r *Registry) ExternalTypes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.externalList...)
}
