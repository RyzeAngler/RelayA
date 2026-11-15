package application

import (
	"errors"
	"testing"

	"github.com/relaya/relaya/src/backend/domain/agent"
)

func TestParseMCPProviderUsesExternalProviderNames(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    agent.Provider
		wantErr bool
	}{
		{name: "codex", input: "codex", want: agent.ProviderCodex},
		{name: "claude", input: "claude", want: agent.ProviderClaudeCode},
		{name: "internal name is rejected", input: "claude-code", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMCPProvider(tt.input)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidArgument) {
					t.Fatalf("parseMCPProvider(%q) error = %v, want invalid argument", tt.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMCPProvider(%q): %v", tt.input, err)
			}
			if got == nil || *got != tt.want {
				t.Fatalf("parseMCPProvider(%q) = %v, want %s", tt.input, got, tt.want)
			}
		})
	}
}
