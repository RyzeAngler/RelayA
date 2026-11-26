// Package agent defines provider endpoints and their runtime sessions.
package agent

import (
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

// Provider identifies an Agent runtime implementation.
type Provider string

const (
	// ProviderCodex identifies the Codex App Server adapter.
	ProviderCodex Provider = "codex"
	// ProviderClaudeCode identifies the Claude Code stream-json adapter.
	ProviderClaudeCode Provider = "claude-code"
)

// ExternalType returns the user-facing API/MCP identifier for the provider.
func (p Provider) ExternalType() string {
	switch p {
	case ProviderClaudeCode:
		return "claude"
	case ProviderCodex:
		return "codex"
	default:
		return string(p)
	}
}

// DisplayName returns the default human-readable name for the provider.
func (p Provider) DisplayName() string {
	switch p {
	case ProviderCodex:
		return "Codex"
	case ProviderClaudeCode:
		return "Claude"
	default:
		return string(p)
	}
}

// CapabilityLabel returns the high-level capability category for UI/API views.
func (p Provider) CapabilityLabel() string {
	switch p {
	case ProviderClaudeCode:
		return "conversation_reasoning"
	default:
		return "code_execution"
	}
}

// ParseExternalType maps an external agent_type / preferred_provider name to a domain Provider.
func ParseExternalType(value string) (Provider, bool) {
	switch value {
	case "codex":
		return ProviderCodex, true
	case "claude":
		return ProviderClaudeCode, true
	default:
		return "", false
	}
}

// SupportedExternalTypes returns the ordered external provider names supported by the domain.
func SupportedExternalTypes() []string {
	return []string{ProviderCodex.ExternalType(), ProviderClaudeCode.ExternalType()}
}

// Capabilities describes operations supported by an AgentEndpoint.
type Capabilities struct {
	Start        bool `json:"start"`
	Resume       bool `json:"resume"`
	Cancel       bool `json:"cancel"`
	StreamEvents bool `json:"stream_events"`
}

// Endpoint is a registered provider installation.
type Endpoint struct {
	ID              identity.AgentID
	DeviceID        identity.DeviceID
	Provider        Provider
	DisplayName     string
	Command         string
	Version         string
	DefaultCWD      string
	Status          string
	Shared          bool
	Capabilities    Capabilities
	LastHeartbeatAt *time.Time
	ProbeLatencyMS  int
	IsDefault       bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Session is one provider process or app-server conversation.
type Session struct {
	ID                identity.SessionID
	AgentID           identity.AgentID
	ProviderSessionID string
	PID               int
	CWD               string
	Status            string
	StartedAt         time.Time
	LastEventAt       time.Time
	EndedAt           *time.Time
}
