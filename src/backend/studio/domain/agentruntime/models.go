package agentruntime

type ModelOption struct {
	ID               string   `json:"id"`
	DisplayName      string   `json:"display_name"`
	ReasoningEfforts []string `json:"reasoning_efforts"`
	SupportsFastMode bool     `json:"supports_fast_mode"`
}

type ModelCatalog struct {
	DefaultModel     string        `json:"default_model"`
	Models           []ModelOption `json:"models"`
	ReasoningEfforts []string      `json:"reasoning_efforts"`
	SupportsFastMode bool          `json:"supports_fast_mode"`
	CustomAllowed    bool          `json:"custom_allowed"`
	Diagnostic       string        `json:"diagnostic"`
	ProbeFailed      bool          `json:"probe_failed,omitempty"`
}
