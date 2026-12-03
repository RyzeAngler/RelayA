package agentruntime

// AgentMetadata contains the shared identity of one supported native driver.
type AgentMetadata struct {
	Type              AgentType
	DisplayName       string
	DefaultExecutable string
	ExecutableEnv     string
}

// AgentTypes returns a fresh ordered list of supported Studio agent types.
func AgentTypes() []AgentType {
	metadata := agentMetadata()
	kinds := make([]AgentType, 0, len(metadata))
	for _, entry := range metadata {
		kinds = append(kinds, entry.Type)
	}
	return kinds
}

// AgentInfo returns metadata by value so callers cannot change the registry.
func AgentInfo(kind AgentType) (AgentMetadata, bool) {
	for _, entry := range agentMetadata() {
		if entry.Type == kind {
			return entry, true
		}
	}
	return AgentMetadata{}, false
}

func agentMetadata() []AgentMetadata {
	return []AgentMetadata{
		{Type: Codex, DisplayName: "Codex", DefaultExecutable: "codex", ExecutableEnv: "SUXUAN_ADAPTER_CODEX_PATH"},
		{Type: Antigravity, DisplayName: "Antigravity", DefaultExecutable: "agy", ExecutableEnv: "SUXUAN_ADAPTER_ANTIGRAVITY_PATH"},
		{Type: Claude, DisplayName: "Claude Code", DefaultExecutable: "claude", ExecutableEnv: "SUXUAN_ADAPTER_CLAUDE_PATH"},
		{Type: DeepSeekHarness, DisplayName: "DeepSeek Harness", DefaultExecutable: "dsh", ExecutableEnv: "SUXUAN_ADAPTER_DEEPSEEK_HARNESS_PATH"},
	}
}
