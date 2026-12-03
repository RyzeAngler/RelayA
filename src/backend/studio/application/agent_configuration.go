package application

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

var ErrInvalidAgentConfiguration = errors.New("invalid agent configuration")

type AgentConfiguration struct {
	AgentType  agentruntime.AgentType `json:"agent_type"`
	Executable string                 `json:"executable"`
	Model      string                 `json:"model"`
}

// Pointer fields distinguish an omitted value from an explicit native reset.
type AgentConfigurationPatch struct {
	Executable *string `json:"executable,omitempty"`
	Model      *string `json:"model,omitempty"`
}

// Configuration is an in-memory immutable value lookup; it performs no I/O.
type AgentConfigurationReader interface {
	Configuration(agentruntime.AgentType) (AgentConfiguration, error)
}

type AgentConfigurationStore interface {
	AgentConfigurationReader
	Get(context.Context, agentruntime.AgentType) (AgentConfiguration, error)
	Patch(context.Context, agentruntime.AgentType, AgentConfigurationPatch) (AgentConfiguration, error)
}

func ValidateAgentConfiguration(value AgentConfiguration) (AgentConfiguration, error) {
	if _, ok := agentruntime.AgentInfo(value.AgentType); !ok {
		return value, fmt.Errorf("%w: unsupported agent type %q", ErrInvalidAgentConfiguration, value.AgentType)
	}
	value.Executable, value.Model = strings.TrimSpace(value.Executable), strings.TrimSpace(value.Model)
	if strings.ContainsFunc(value.Executable, unicode.IsControl) || strings.ContainsFunc(value.Model, unicode.IsControl) {
		return value, fmt.Errorf("%w: executable and model must not contain control characters", ErrInvalidAgentConfiguration)
	}
	if value.Executable != "" && !filepath.IsAbs(value.Executable) {
		return value, fmt.Errorf("%w: executable must be an absolute path or empty to use the configured native default", ErrInvalidAgentConfiguration)
	}
	if strings.HasPrefix(value.Model, "-") {
		return value, fmt.Errorf("%w: model must not begin with a dash", ErrInvalidAgentConfiguration)
	}
	return value, nil
}
