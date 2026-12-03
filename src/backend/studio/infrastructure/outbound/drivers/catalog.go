package drivers

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func describeCommand(ctx context.Context, config CommandConfig, entry agentruntime.CatalogEntry) (agentruntime.CatalogEntry, error) {
	entry.Source, entry.Protocol = agentruntime.Builtin, "builtin"
	entry.Capabilities = agentruntime.AdapterCapabilities{
		StudioChat: true, ReadOnly: entry.AgentType != agentruntime.DeepSeekHarness,
		HubTask:         entry.AgentType == agentruntime.Codex || entry.AgentType == agentruntime.Claude,
		ProjectRegister: entry.AgentType == agentruntime.Codex, ListModels: entry.AgentType != agentruntime.Claude,
	}
	if metadata, ok := agentruntime.AgentInfo(entry.AgentType); ok {
		entry.DisplayName = metadata.DisplayName
	}
	if err := ctx.Err(); err != nil {
		return entry, err
	}
	executable, err := resolveExecutable(config)
	if err != nil {
		entry.Diagnostic = err.Error()
		return entry, nil
	}
	entry.Executable = executable
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output := &diagnosticBuffer{}
	err = runCommand(probeCtx, processRequest{config: config, args: []string{"--version"}}, func(reader io.Reader) error {
		_, copyErr := io.Copy(output, reader)
		return copyErr
	})
	if ctx.Err() != nil {
		return entry, ctx.Err()
	}
	if err != nil {
		entry.Diagnostic = err.Error()
		return entry, nil
	}
	entry.Version = strings.SplitN(output.String(), "\n", 2)[0]
	if entry.Version == "" {
		entry.Diagnostic = "版本探测未返回版本信息"
		return entry, nil
	}
	entry.Available = true
	return entry, nil
}

func resolveExecutable(config CommandConfig) (string, error) {
	name := config.Executable
	if filepath.IsAbs(name) || strings.ContainsAny(name, `/\`) {
		if executableFile(name) {
			return filepath.Abs(name)
		}
		return "", fmt.Errorf("找不到可执行文件 %q", name)
	}
	for _, directory := range filepath.SplitList(environmentValue(config.Environment, "PATH")) {
		if directory == "" || !filepath.IsAbs(directory) {
			continue
		}
		for _, suffix := range executableSuffixes(config.Environment) {
			candidate := filepath.Join(directory, name+suffix)
			if executableFile(candidate) {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("找不到 %q，请在服务环境中安装 CLI 并重新扫描", name)
}

func executableSuffixes(environment []string) []string {
	return executableSuffixesForOS(environment, runtime.GOOS)
}

func executableSuffixesForOS(environment []string, platform string) []string {
	if platform != "windows" {
		return []string{""}
	}
	extensions := environmentValue(environment, "PATHEXT")
	if extensions == "" {
		extensions = ".COM;.EXE;.BAT;.CMD"
	}
	result := []string{".cmd", ".exe", ".bat"}
	for _, suffix := range strings.Split(strings.ToLower(extensions), ";") {
		if suffix != "" && suffix != ".cmd" && suffix != ".exe" && suffix != ".bat" {
			result = append(result, suffix)
		}
	}
	return append(result, "")
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0)
}

func environmentValue(environment []string, key string) string {
	for i := len(environment) - 1; i >= 0; i-- {
		name, value, ok := strings.Cut(environment[i], "=")
		if ok && (name == key || runtime.GOOS == "windows" && strings.EqualFold(name, key)) {
			return value
		}
	}
	return ""
}

func nativeHome(config CommandConfig, variable, suffix string) string {
	if home := environmentValue(config.Environment, variable); home != "" {
		return home
	}
	home := environmentValue(config.Environment, "HOME")
	if home == "" {
		home = environmentValue(config.Environment, "USERPROFILE")
	}
	return filepath.Join(home, suffix)
}

func antigravityDesktopAvailable(config CommandConfig) bool {
	home := nativeHome(config, "HOME", "")
	for _, app := range []string{
		"/Applications/Antigravity.app", filepath.Join(home, "Applications", "Antigravity.app"),
	} {
		if info, err := os.Stat(app); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// Probe only non-interactive help on the resolved executable. These are the
// options actually used by each structured chat driver.
func probeChatProtocol(ctx context.Context, kind agentruntime.AgentType, command CommandConfig) error {
	args := []string{"--help"}
	var required []string
	switch kind {
	case agentruntime.Codex:
		args = []string{"exec", "--help"}
		required = []string{"--json"}
	case agentruntime.Antigravity:
		required = []string{"--input-format", "--output-format"}
	case agentruntime.Claude:
		required = []string{"--print", "--verbose", "--output-format", "stream-json", "--resume", "--permission-mode", "--model"}
	case agentruntime.DeepSeekHarness:
		required = []string{"--profile", "--dump-config"}
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var help strings.Builder
	if err := runCommand(probe, processRequest{config: command, args: args, includeStderr: true}, func(output io.Reader) error {
		_, err := io.Copy(&help, io.LimitReader(output, 256<<10))
		return err
	}); err != nil {
		return fmt.Errorf("会话协议探测失败: %w", err)
	}
	for _, flag := range required {
		if !strings.Contains(help.String(), flag) {
			return fmt.Errorf("当前 CLI 未声明会话所需的 %s", flag)
		}
	}
	return nil
}
