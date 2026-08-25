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

// Capabilities describes operations supported by an AgentEndpoint.
type Capabilities struct {
	Start            bool `json:"start"`
	Resume           bool `json:"resume"`
	Cancel           bool `json:"cancel"`
	StreamEvents     bool `json:"stream_events"`
	StructuredOutput bool `json:"structured_output"`
	HumanInput       bool `json:"human_input"`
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
