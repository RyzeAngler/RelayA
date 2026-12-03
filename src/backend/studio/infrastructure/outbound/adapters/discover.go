package adapters

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type Root struct {
	Path   string
	Source agentruntime.AdapterSource
}
type Execute func(context.Context, string, string, string, func(io.Reader) error) error
type Discovery struct {
	Adapters    []*ExternalAdapter
	Directories []string
	Diagnostics []string
}

func Discover(ctx context.Context, roots []Root, env func(string) string, execute Execute) Discovery {
	result := Discovery{Directories: []string{}, Diagnostics: []string{}}
	seenDirs := map[string]bool{}
	seenIDs := map[agentruntime.AgentType]bool{}
	for _, root := range roots {
		if !filepath.IsAbs(root.Path) {
			result.Diagnostics = append(result.Diagnostics, fmt.Sprintf("invalid adapter directory (absolute path required): %q", root.Path))
			continue
		}
		path := filepath.Clean(root.Path)
		if seenDirs[path] {
			continue
		}
		seenDirs[path] = true
		result.Directories = append(result.Directories, path)
		entries, err := os.ReadDir(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				result.Diagnostics = append(result.Diagnostics, err.Error())
			}
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			dir := filepath.Join(path, entry.Name())
			plugin, err := load(dir, root.Source, execute)
			if err == nil && seenIDs[plugin.AgentType()] {
				err = fmt.Errorf("duplicate adapter id %q", plugin.AgentType())
			}
			if err != nil {
				result.Diagnostics = append(result.Diagnostics, fmt.Sprintf("%s: %v", dir, err))
				continue
			}
			seenIDs[plugin.AgentType()] = true
			result.Adapters = append(result.Adapters, plugin)
		}
	}
	var group sync.WaitGroup
	slots := make(chan struct{}, 16)
	for _, plugin := range result.Adapters {
		group.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			plugin.probe(ctx, env(plugin.manifest.CLI.EnvOverride))
		})
	}
	group.Wait()
	return result
}
func load(dir string, source agentruntime.AdapterSource, execute Execute) (*ExternalAdapter, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("plugin directory cannot be a symlink")
	}
	folder, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	name := filepath.Join(folder, "suxuan-adapter.json")
	info, err = os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 128<<10 {
		return nil, errors.New("invalid adapter manifest file")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 128<<10+1))
	if err != nil {
		return nil, err
	}
	var wire struct {
		agentruntime.AdapterManifest
		Capabilities *agentruntime.AdapterCapabilities `json:"capabilities"`
	}
	if len(data) > 128<<10 {
		return nil, errors.New("manifest too large")
	}
	if err = json.Unmarshal(data, &wire); err != nil {
		return nil, err
	}
	if wire.Capabilities == nil {
		return nil, errors.New("manifest capabilities required")
	}
	manifest := wire.AdapterManifest
	manifest.Capabilities = *wire.Capabilities
	if err = agentruntime.ValidateAgentType(manifest.ID); err != nil {
		return nil, err
	}
	if string(manifest.ID) != filepath.Base(dir) {
		return nil, errors.New("adapter id must match directory name")
	}
	if _, reserved := agentruntime.AgentInfo(manifest.ID); reserved {
		return nil, errors.New("reserved builtin adapter id")
	}
	if manifest.SchemaVersion != 1 || manifest.Protocol != agentruntime.AdapterProtocol {
		return nil, errors.New("unsupported schema_version or protocol")
	}
	if strings.TrimSpace(manifest.DisplayName) == "" || strings.TrimSpace(manifest.Version) == "" {
		return nil, errors.New("display_name and version required")
	}
	expected := "SUXUAN_ADAPTER_" + strings.ToUpper(strings.ReplaceAll(string(manifest.ID), "-", "_")) + "_PATH"
	if manifest.CLI.EnvOverride != "" && manifest.CLI.EnvOverride != expected {
		return nil, errors.New("invalid adapter env_override")
	}
	if !filepath.IsLocal(manifest.Entrypoint) {
		return nil, errors.New("entrypoint must be local to plugin directory")
	}
	entry, err := filepath.EvalSymlinks(filepath.Join(folder, manifest.Entrypoint))
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(folder, entry)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, errors.New("entrypoint escapes adapter directory")
	}
	info, err = executable(entry)
	if err != nil {
		return nil, err
	}
	catalog := agentruntime.CatalogEntry{AgentType: manifest.ID, DisplayName: manifest.DisplayName, Source: source, PluginVersion: manifest.Version, PluginPath: dir, Protocol: manifest.Protocol, Capabilities: manifest.Capabilities, NativeStorageHint: manifest.CLI.NativeStorageHint, VisibilityBoundary: manifest.CLI.VisibilityBoundary}
	return &ExternalAdapter{manifest: manifest, entry: entry, entryFile: info, catalog: catalog, execute: execute}, nil
}
func executable(path string) (os.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("executable must be an absolute path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) || (runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") && !strings.EqualFold(filepath.Ext(path), ".com")) {
		return nil, fmt.Errorf("not a directly executable file: %s", path)
	}
	return info, nil
}
func checkFile(path string, pinned os.FileInfo) error {
	info, err := executable(path)
	if err != nil {
		return err
	}
	if pinned == nil || !os.SameFile(info, pinned) || info.Size() != pinned.Size() || info.ModTime() != pinned.ModTime() {
		return fmt.Errorf("adapter executable changed; rescan required: %s", path)
	}
	return nil
}
