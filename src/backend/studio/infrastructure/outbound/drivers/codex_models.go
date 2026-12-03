package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type codexModelListing struct {
	NextCursor string `json:"nextCursor"`
	Data       []struct {
		Model       string `json:"model"`
		DisplayName string `json:"displayName"`
		IsDefault   bool   `json:"isDefault"`
		Hidden      bool   `json:"hidden"`
		Efforts     []struct {
			Effort string `json:"reasoningEffort"`
		} `json:"supportedReasoningEfforts"`
		Tiers []struct {
			ID string `json:"id"`
		} `json:"serviceTiers"`
		Speeds []string `json:"additionalSpeedTiers"`
	} `json:"data"`
}

func discoverCodexModels(ctx context.Context, command CommandConfig, value *agentruntime.ModelCatalog) error {
	config, configErr := readCodexCatalogConfig(command)
	live := *value
	liveErr := queryCodexModels(ctx, command, &live)
	if liveErr == nil {
		*value = live
	} else if cacheErr := readCodexCatalogCache(command, config, value); cacheErr != nil {
		liveErr = errors.Join(liveErr, cacheErr)
	} else {
		liveErr = fmt.Errorf("实时探测失败，显示 Codex 本地模型目录: %w", liveErr)
	}
	if config.Model != "" {
		value.DefaultModel = config.Model
	}
	return errors.Join(configErr, liveErr)
}

func queryCodexModels(ctx context.Context, command CommandConfig, value *agentruntime.ModelCatalog) error {
	input, output := io.Pipe()
	defer input.Close()
	defer output.Close()
	request := processRequest{config: command, args: []string{"app-server"}, stdin: input}
	return runCommand(ctx, request, func(reader io.Reader) error {
		defer output.Close()
		decoder := json.NewDecoder(io.LimitReader(reader, 16<<20))
		encoder := json.NewEncoder(output)
		clientInfo := map[string]string{"name": "suxuan", "version": "3"}
		if err := encoder.Encode(codexCatalogRequest{1, "initialize", map[string]map[string]string{"clientInfo": clientInfo}}); err != nil {
			return err
		}
		if err := readCodexCatalogResponse(decoder, 1, nil); err != nil {
			return err
		}
		if err := encoder.Encode(struct {
			Method string `json:"method"`
		}{"initialized"}); err != nil {
			return err
		}
		return readCodexCatalogPages(encoder, decoder, value)
	})
}

type codexCatalogRequest struct {
	ID     int         `json:"id"`
	Method string      `json:"method"`
	Params interface{} `json:"params"`
}

func readCodexCatalogPages(encoder *json.Encoder, decoder *json.Decoder, value *agentruntime.ModelCatalog) error {
	var cursor string
	for id := 2; id <= 11; id++ {
		params := struct {
			Limit  int    `json:"limit"`
			Cursor string `json:"cursor,omitempty"`
		}{100, cursor}
		if err := encoder.Encode(codexCatalogRequest{id, "model/list", params}); err != nil {
			return err
		}
		var listing codexModelListing
		if err := readCodexCatalogResponse(decoder, id, &listing); err != nil {
			return err
		}
		appendCodexModels(value, listing)
		if listing.NextCursor == "" && len(value.Models) != 0 {
			return nil
		}
		if listing.NextCursor == cursor || listing.NextCursor == "" {
			return errors.New("Codex model/list 未返回可用模型或有效分页游标")
		}
		cursor = listing.NextCursor
	}
	return errors.New("Codex model/list 超出探测分页上限")
}

func appendCodexModels(value *agentruntime.ModelCatalog, listing codexModelListing) {
	for _, model := range listing.Data {
		if model.Hidden || model.Model == "" {
			continue
		}
		option := agentruntime.ModelOption{ID: model.Model, DisplayName: model.DisplayName, ReasoningEfforts: []string{}}
		for _, effort := range model.Efforts {
			option.ReasoningEfforts = append(option.ReasoningEfforts, effort.Effort)
		}
		for _, tier := range model.Tiers {
			option.SupportsFastMode = option.SupportsFastMode || isFastTier(tier.ID)
		}
		for _, speed := range model.Speeds {
			option.SupportsFastMode = option.SupportsFastMode || isFastTier(speed)
		}
		if model.IsDefault {
			value.DefaultModel = model.Model
		}
		value.Models = append(value.Models, option)
		value.SupportsFastMode = value.SupportsFastMode || option.SupportsFastMode
		addEfforts(value, option.ReasoningEfforts)
	}
}

func readCodexCatalogResponse(decoder *json.Decoder, id int, target *codexModelListing) error {
	for {
		var response struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := decoder.Decode(&response); err != nil {
			return fmt.Errorf("读取 Codex 模型探测响应: %w", err)
		}
		if response.ID != id {
			continue
		}
		if response.Error != nil {
			return fmt.Errorf("Codex 模型探测失败: %s", response.Error.Message)
		}
		if target == nil {
			return nil
		}
		return json.Unmarshal(response.Result, target)
	}
}
