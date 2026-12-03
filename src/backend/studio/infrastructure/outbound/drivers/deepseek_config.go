package drivers

import (
	"context"
	"errors"
	"io"
	"time"

	"go.yaml.in/yaml/v3"
)

// The SDK initialize message needs a resolved route. Ask the installed CLI to
// compose its own SDK profile, including user overrides. Read only literal
// strings on the active default-model plugin, never evaluate YAML expressions.
func deepSeekRoute(ctx context.Context, command CommandConfig, model, workingDir string) (string, string, error) {
	provider := deepSeekProvider(command)
	if model == "" {
		model = environmentValue(command.Environment, "DSH_MODEL")
	}
	if provider != "" && model != "" {
		return provider, model, nil
	}
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	request := processRequest{config: command, args: []string{"--profile", "sdk", "--dump-config"}, workingDir: workingDir}
	var nativeProvider, nativeModel string
	err := runCommand(probe, request, func(reader io.Reader) error {
		const limit = 4 << 20
		data, err := io.ReadAll(io.LimitReader(reader, limit+1))
		if err != nil {
			return err
		}
		if len(data) > limit {
			return errors.New("SDK configuration exceeds read limit")
		}
		nativeProvider, nativeModel, err = readDeepSeekRoute(data)
		return err
	})
	if err != nil {
		if probe.Err() != nil {
			return "", "", probe.Err()
		}
		// Dumps and their parser diagnostics can include unrelated private
		// configuration values. Do not copy the rendered config into user logs.
		return "", "", errors.New("无法读取 DeepSeek Harness 原生 SDK 路由，请检查 dsh --profile sdk --dump-config 或设置 DSH_PROVIDER、DSH_MODEL")
	}
	if provider == "" {
		provider = nativeProvider
	}
	if model == "" {
		model = nativeModel
	}
	return provider, model, nil
}

func readDeepSeekRoute(data []byte) (string, string, error) {
	var entries []struct {
		ID       string
		Name     string
		Disabled yaml.Node
		Config   struct{ Provider, Model yaml.Node }
	}
	if err := yaml.Unmarshal(data, &entries); err != nil {
		return "", "", err
	}
	for _, entry := range entries {
		if entry.ID != "agent-default-model" || entry.Name != "@deepseek-ai/dsh-agent-default-model" {
			continue
		}
		if entry.Disabled.Kind != 0 && (entry.Disabled.ShortTag() != "!!bool" || entry.Disabled.Value != "false") {
			continue
		}
		return literalSetting(entry.Config.Provider), literalSetting(entry.Config.Model), nil
	}
	return "", "", nil
}

func literalSetting(value yaml.Node) string {
	if value.Kind == yaml.ScalarNode && value.ShortTag() == "!!str" {
		return value.Value
	}
	return ""
}
