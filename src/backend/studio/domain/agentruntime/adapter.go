package agentruntime

import (
	"fmt"
	"regexp"
)

const AdapterProtocol = "suxuan.adapter.v1"

type AdapterSource string

const (
	Builtin AdapterSource = "builtin"
	Bundled AdapterSource = "bundled"
	User    AdapterSource = "user"
	Env     AdapterSource = "env"
)

var adapterID = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

func ValidateAgentType(kind AgentType) error {
	if len(kind) < 2 || len(kind) > 48 || !adapterID.MatchString(string(kind)) {
		return fmt.Errorf("invalid adapter id %q", kind)
	}
	return nil
}

type AdapterCapabilities struct {
	ReadOnly        bool `json:"read_only"`
	StudioChat      bool `json:"studio_chat"`
	NativeTUI       bool `json:"native_tui"`
	HubTask         bool `json:"hub_task"`
	ProjectRegister bool `json:"project_register"`
	ListModels      bool `json:"list_models"`
}
type AdapterCLI struct {
	DefaultExecutables []string `json:"default_executables"`
	EnvOverride        string   `json:"env_override"`
	NativeStorageHint  string   `json:"native_storage_hint"`
	VisibilityBoundary string   `json:"visibility_boundary"`
}
type AdapterManifest struct {
	SchemaVersion int                 `json:"schema_version"`
	ID            AgentType           `json:"id"`
	DisplayName   string              `json:"display_name"`
	Version       string              `json:"version"`
	Description   string              `json:"description"`
	Protocol      string              `json:"protocol"`
	Entrypoint    string              `json:"entrypoint"`
	Capabilities  AdapterCapabilities `json:"capabilities"`
	CLI           AdapterCLI          `json:"cli"`
}

type CatalogSnapshot struct {
	Agents      []CatalogEntry `json:"agents"`
	AdapterDirs []string       `json:"adapter_dirs"`
	Diagnostics []string       `json:"diagnostics"`
}
