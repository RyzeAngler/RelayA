// Package clireleases reads release metadata from the CLI publishers' distribution channels.
package clireleases

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"golang.org/x/mod/semver"
)

type Checker struct{ Client *http.Client }

// NewChecker restricts release reads to the publisher endpoint selected for the adapter.
func NewChecker() Checker {
	return Checker{Client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
}

func releaseEndpoint(kind agentruntime.AgentType) string {
	const npm = "https://registry.npmjs.org/"
	switch kind {
	case agentruntime.Codex:
		return npm + "@openai%2fcodex/latest"
	case agentruntime.Claude:
		return npm + "@anthropic-ai%2fclaude-code/latest"
	case agentruntime.DeepSeekHarness:
		return npm + "@deepseek-ai%2fdsh/latest"
	case agentruntime.Antigravity:
		if runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64" {
			return ""
		}
		switch runtime.GOOS {
		case "darwin", "linux", "windows", "android":
		default:
			return ""
		}
		platform := runtime.GOOS + "_" + runtime.GOARCH
		if runtime.GOOS == "linux" {
			arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
			if _, err := os.Stat(filepath.Join("/lib", "libc.musl-"+arch+".so.1")); err == nil {
				platform += "_musl"
			}
		}
		// Platform manifest published by https://antigravity.google/cli/install.sh.
		return "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/" + platform + ".json"
	}
	return ""
}

func installedSemver(line string) string {
	for _, field := range strings.Fields(line) {
		v := "v" + strings.TrimPrefix(strings.Trim(field, "()"), "v")
		if semver.IsValid(v) && strings.Count(strings.SplitN(strings.SplitN(v, "+", 2)[0], "-", 2)[0], ".") == 2 {
			return v
		}
	}
	return ""
}

func (c Checker) Check(ctx context.Context, entry agentruntime.CatalogEntry) (agentruntime.ReleaseComparison, error) {
	result := agentruntime.ReleaseComparison{Status: "source_unknown", Installed: entry.Version}
	if entry.Source != agentruntime.Builtin {
		return result, nil
	}
	result.Source = releaseEndpoint(entry.AgentType)
	if result.Source == "" {
		return result, nil
	}
	installed := installedSemver(entry.Version)
	if installed == "" {
		result.Status = "version_unknown"
		return result, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, result.Source, nil)
	if err != nil {
		return result, err
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return result, fmt.Errorf("查询发布源失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("发布源返回 HTTP %d", resp.StatusCode)
	}
	var release struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&release); err != nil {
		return result, fmt.Errorf("读取发布源版本失败: %w", err)
	}
	latest := "v" + strings.TrimPrefix(release.Version, "v")
	if !semver.IsValid(latest) {
		return result, fmt.Errorf("发布源未返回有效版本")
	}
	result.Latest = release.Version
	switch semver.Compare(installed, latest) {
	case -1:
		result.Status = "available"
	case 0:
		result.Status = "current"
	case 1:
		result.Status = "ahead"
	}
	return result, nil
}
