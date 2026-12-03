package projectregister

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/projectdir"
)

type Registrar struct{ configPath string }

func New() *Registrar { return &Registrar{} }

func NewWithConfigPath(path string) *Registrar { return &Registrar{configPath: path} }

func (registrar *Registrar) EnsureProject(ctx context.Context, kind agentruntime.AgentType, root string) (chatroom.ProjectSync, error) {
	var result chatroom.ProjectSync
	if err := ctx.Err(); err != nil {
		return result, err
	}
	canonical, err := projectdir.Resolve(root)
	if err != nil {
		return result, err
	}
	switch kind {
	case agentruntime.Claude, agentruntime.Antigravity, agentruntime.DeepSeekHarness:
		return chatroom.ProjectSync{Status: "cwd_only"}, nil
	case agentruntime.Codex:
		path := registrar.configPath
		if path == "" {
			path, err = codexConfigPath()
			if err != nil {
				return result, err
			}
		}
		if err := ensureCodexTrust(ctx, path, canonical); err != nil {
			return result, fmt.Errorf("Codex config.toml: %w", err)
		}
		return chatroom.ProjectSync{Status: "registered", Target: path}, nil
	default:
		return result, fmt.Errorf("unsupported agent %q", kind)
	}
}

func codexConfigPath() (string, error) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(userHome, ".codex")
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("CODEX_HOME must be absolute")
	}
	return filepath.Join(home, "config.toml"), nil
}
