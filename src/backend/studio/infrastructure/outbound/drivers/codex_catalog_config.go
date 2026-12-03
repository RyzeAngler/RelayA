package drivers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type codexCatalogConfig struct {
	Model       string `toml:"model"`
	CatalogPath string `toml:"model_catalog_json"`
}

func readCodexCatalogConfig(command CommandConfig) (codexCatalogConfig, error) {
	var config codexCatalogConfig
	path := filepath.Join(nativeHome(command, "CODEX_HOME", ".codex"), "config.toml")
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, fmt.Errorf("读取 Codex 配置: %w", err)
	}
	decodeErr := toml.NewDecoder(io.LimitReader(file, 4<<20)).Decode(&config)
	return config, errors.Join(decodeErr, file.Close())
}

func readCodexCatalogCache(command CommandConfig, config codexCatalogConfig, value *agentruntime.ModelCatalog) error {
	home := nativeHome(command, "CODEX_HOME", ".codex")
	path := config.CatalogPath
	if path == "" {
		path = "models_cache.json"
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(home, path)
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("读取 Codex 本地模型目录: %w", err)
	}
	var catalog struct {
		Models []codexCachedModel `json:"models"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(file, 16<<20)).Decode(&catalog)
	if err := errors.Join(decodeErr, file.Close()); err != nil {
		return fmt.Errorf("解析 Codex 本地模型目录: %w", err)
	}
	for _, model := range catalog.Models {
		if model.ID != "" && model.Visibility != "hide" && model.Visibility != "hidden" {
			model.appendTo(value)
		}
	}
	if len(value.Models) == 0 {
		return errors.New("Codex 本地模型目录没有可选模型")
	}
	return nil
}

type codexCachedModel struct {
	ID          string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
	Efforts     []struct {
		ID string `json:"effort"`
	} `json:"supported_reasoning_levels"`
	Tiers []struct {
		ID string `json:"id"`
	} `json:"service_tiers"`
	Speeds []string `json:"additional_speed_tiers"`
}

func (model codexCachedModel) appendTo(value *agentruntime.ModelCatalog) {
	option := agentruntime.ModelOption{ID: model.ID, DisplayName: model.DisplayName, ReasoningEfforts: []string{}}
	for _, effort := range model.Efforts {
		option.ReasoningEfforts = append(option.ReasoningEfforts, effort.ID)
	}
	for _, tier := range model.Tiers {
		option.SupportsFastMode = option.SupportsFastMode || isFastTier(tier.ID)
	}
	for _, speed := range model.Speeds {
		option.SupportsFastMode = option.SupportsFastMode || isFastTier(speed)
	}
	value.Models = append(value.Models, option)
	value.SupportsFastMode = value.SupportsFastMode || option.SupportsFastMode
	addEfforts(value, option.ReasoningEfforts)
}
