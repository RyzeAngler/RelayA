// Package agentruntime defines native coding-agent turns and streaming events.
package agentruntime

import "encoding/json"

type AgentType string

const (
	Claude          AgentType = "claude"
	Codex           AgentType = "codex"
	Antigravity     AgentType = "antigravity"
	DeepSeekHarness AgentType = "deepseek-harness"
)

type TurnRequest struct {
	Interact          InteractionHandler `json:"-"`
	SubmissionID      string             `json:"submission_id,omitempty"`
	RoomAgentID       string             `json:"room_agent_id"`
	WorkingDir        string             `json:"working_dir"`
	Prompt            string             `json:"prompt"`
	ProviderSessionID string             `json:"provider_session_id"`
	NoFileEditHint    bool               `json:"no_file_edit_hint,omitempty"`
	Model             string             `json:"model"`
	ReasoningEffort   string             `json:"reasoning_effort"`
	FastMode          bool               `json:"fast_mode"`
}

type EventType string

const (
	// ContextSynced is reserved by Studio and cannot be emitted by providers.
	ContextSynced  EventType = "context_synced"
	SessionStarted EventType = "session_started"
	TextDelta      EventType = "text_delta"
	ToolStep       EventType = "tool_step"
	RawUsage       EventType = "raw_usage"
	Completed      EventType = "completed"
	Failed         EventType = "failed"
	Cancelled      EventType = "cancelled"
)

// RawJSON retains the provider event, including usage and tool payloads that the
// caller may understand more precisely than the common presentation fields.
type NormalizedStreamEvent struct {
	FinalText         string          `json:"final_text,omitempty"`
	Phase             string          `json:"phase,omitempty"`
	Type              EventType       `json:"type"`
	ProviderSessionID string          `json:"provider_session_id,omitempty"`
	Text              string          `json:"text,omitempty"`
	CapabilityKind    string          `json:"capability_kind,omitempty"`
	Name              string          `json:"name,omitempty"`
	TouchedFiles      []string        `json:"touched_files,omitempty"`
	UsageKind         string          `json:"usage_kind,omitempty"`
	NativeStorageHint string          `json:"native_storage_hint,omitempty"`
	Error             string          `json:"error,omitempty"`
	RawJSON           json.RawMessage `json:"raw_json,omitempty"`
}

type CatalogEntry struct {
	Source        AdapterSource       `json:"source"`
	PluginVersion string              `json:"plugin_version"`
	PluginPath    string              `json:"plugin_path"`
	Protocol      string              `json:"protocol"`
	Capabilities  AdapterCapabilities `json:"capabilities"`
	NativeTUI     bool                `json:"native_tui"`
	HubAvailable  bool                `json:"hub_available"`

	AgentType           AgentType `json:"agent_type"`
	DisplayName         string    `json:"display_name"`
	Available           bool      `json:"available"`
	Executable          string    `json:"executable"`
	Version             string    `json:"version"`
	InstallHint         string    `json:"install_hint"`
	NativeStorageHint   string    `json:"native_storage_hint"`
	VisibilityBoundary  string    `json:"visibility_boundary"`
	DesktopAppAvailable bool      `json:"desktop_app_available"`
	Diagnostic          string    `json:"diagnostic"`
}
