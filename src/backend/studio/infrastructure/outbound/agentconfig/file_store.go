// Package agentconfig persists only Studio-owned CLI paths and model defaults.
// It never discovers or modifies a provider's native home or credentials.
package agentconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type FileStore struct {
	path   string
	mu     sync.RWMutex
	values map[agentruntime.AgentType]application.AgentConfiguration
}

type fileDocument struct {
	Agents []application.AgentConfiguration `json:"agents"`
}

func NewFileStore(path string) (*FileStore, error) {
	if path == "" {
		return nil, errors.New("studio agent configuration path is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve studio agent configuration: %w", err)
	}
	values := defaultConfigurations()
	if err := loadConfigurations(absolute, values); err != nil {
		return nil, err
	}
	return &FileStore{path: absolute, values: values}, nil
}

func (s *FileStore) Configuration(kind agentruntime.AgentType) (application.AgentConfiguration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.values[kind]
	if !ok {
		return application.AgentConfiguration{}, fmt.Errorf("%w: unsupported agent type %q", application.ErrInvalidAgentConfiguration, kind)
	}
	return value, nil
}

func (s *FileStore) Get(ctx context.Context, kind agentruntime.AgentType) (application.AgentConfiguration, error) {
	if err := ctx.Err(); err != nil {
		return application.AgentConfiguration{}, err
	}
	return s.Configuration(kind)
}

func (s *FileStore) Patch(ctx context.Context, kind agentruntime.AgentType, patch application.AgentConfigurationPatch) (application.AgentConfiguration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return application.AgentConfiguration{}, err
	}
	value, ok := s.values[kind]
	if !ok {
		return value, fmt.Errorf("%w: unsupported agent type %q", application.ErrInvalidAgentConfiguration, kind)
	}
	if patch.Executable != nil {
		value.Executable = *patch.Executable
	}
	if patch.Model != nil {
		value.Model = *patch.Model
	}
	value, err := application.ValidateAgentConfiguration(value)
	if err != nil {
		return value, err
	}
	document := fileDocument{Agents: []application.AgentConfiguration{}}
	for _, agent := range agentruntime.AgentTypes() {
		item := s.values[agent]
		if agent == kind {
			item = value
		}
		document.Agents = append(document.Agents, item)
	}
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return value, fmt.Errorf("encode studio agent configuration: %w", err)
	}
	if err := atomicWrite(ctx, s.path, append(encoded, '\n')); err != nil {
		return value, err
	}
	// Persistence is the commit point. Existing driver instances captured their
	// own configuration and are never mutated by this replacement.
	s.values[kind] = value
	return value, nil
}

func defaultConfigurations() map[agentruntime.AgentType]application.AgentConfiguration {
	values := make(map[agentruntime.AgentType]application.AgentConfiguration)
	for _, kind := range agentruntime.AgentTypes() {
		values[kind] = application.AgentConfiguration{AgentType: kind}
	}
	return values
}

func loadConfigurations(path string, values map[agentruntime.AgentType]application.AgentConfiguration) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect studio agent configuration: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("studio agent configuration must be a regular file")
	}
	if info.Size() > 1024*1024 {
		return errors.New("studio agent configuration exceeds one MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read studio agent configuration: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var document fileDocument
	if err := decoder.Decode(&document); err != nil {
		return fmt.Errorf("decode studio agent configuration: %w", err)
	}
	if document.Agents == nil {
		return errors.New("studio agent configuration requires an agents array")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("studio agent configuration contains trailing JSON data")
	}
	seen := make(map[agentruntime.AgentType]bool)
	for _, item := range document.Agents {
		value, err := application.ValidateAgentConfiguration(item)
		if err != nil {
			return err
		}
		if seen[value.AgentType] {
			return fmt.Errorf("duplicate studio agent configuration %q", value.AgentType)
		}
		seen[value.AgentType], values[value.AgentType] = true, value
	}
	return nil
}

var _ application.AgentConfigurationStore = (*FileStore)(nil)
