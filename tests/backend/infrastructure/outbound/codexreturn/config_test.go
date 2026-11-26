//go:build unix

package codexreturn_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relaya/relaya/src/backend/infrastructure/outbound/codexreturn"
)

func TestNewFromConfigFileAndValidation(t *testing.T) {
	adapter, directory := newProtocolAdapter(t, new(protocolServer))
	configJSON, err := json.Marshal(adapter.Config())
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "return.json")
	for _, tc := range []struct {
		name, content string
		valid         bool
	}{
		{"valid", string(configJSON), true},
		{"unknown_field", strings.TrimSuffix(string(configJSON), "}") + `,"runtime":"other"}`, false},
		{"trailing_object", string(configJSON) + " {}", false},
		{"malformed", "{", false},
		{"over_limit", string(configJSON) + strings.Repeat(" ", 64*1024), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(configPath, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			loaded, err := codexreturn.NewFromConfigFile(configPath)
			if (err == nil) != tc.valid {
				t.Fatalf("NewFromConfigFile = %v, valid %v", err, tc.valid)
			}
			if tc.valid {
				capability, err := loaded.Check(t.Context(), testThread)
				if err != nil || !capability.Available {
					t.Fatalf("loaded Check = %+v, %v", capability, err)
				}
			}
		})
	}
	if _, err := codexreturn.NewFromConfigFile("relative.json"); err == nil {
		t.Fatal("accepted relative config path")
	}
	if _, err := codexreturn.NewFromConfigFile(filepath.Join(directory, "missing.json")); err == nil {
		t.Fatal("accepted missing config")
	}
	for _, field := range []string{"endpoint", "tcp", "host", "query", "fragment", "relative_socket", "unclean_socket", "home", "profile", "version", "threads", "duplicate", "invalid_thread"} {
		t.Run(field, func(t *testing.T) {
			invalid := adapter.Config()
			switch field {
			case "endpoint":
				invalid.Endpoint = "%"
			case "tcp":
				invalid.Endpoint = "ws://127.0.0.1:1234"
			case "host":
				invalid.Endpoint = "unix://remote/tmp/socket"
			case "query":
				invalid.Endpoint += "?runtime=other"
			case "fragment":
				invalid.Endpoint += "#other"
			case "relative_socket":
				invalid.Endpoint = "unix:relative"
			case "unclean_socket":
				invalid.Endpoint = "unix:///tmp/../socket"
			case "home":
				invalid.CodexHome = "relative/home"
			case "profile":
				invalid.ProfileRef = "untrusted\ninput"
			case "version":
				invalid.ServerVersion = "0.155.0"
			case "threads":
				invalid.ThreadIDs = nil
			case "duplicate":
				invalid.ThreadIDs = []string{testThread, testThread}
			case "invalid_thread":
				invalid.ThreadIDs = []string{"00000000-0000-0000-0000-000000000000"}
			}
			if _, err := codexreturn.New(invalid); err == nil {
				t.Fatalf("accepted invalid %s", field)
			}
		})
	}
}

func TestTrustedConfigAndSocketPermissions(t *testing.T) {
	adapter, directory := newProtocolAdapter(t, new(protocolServer))
	configJSON, _ := json.Marshal(adapter.Config())
	configPath := filepath.Join(directory, "return.json")
	if err := os.WriteFile(configPath, configJSON, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := codexreturn.NewFromConfigFile(configPath); err == nil {
		t.Fatal("accepted writable config")
	}
	if err := os.Chmod(configPath, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(directory, "link.json")
	if err := os.Symlink(configPath, link); err != nil {
		t.Fatal(err)
	}
	if _, err := codexreturn.NewFromConfigFile(link); err == nil {
		t.Fatal("accepted config symlink")
	}
	if err := os.Chmod(directory, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := codexreturn.NewFromConfigFile(configPath); err == nil {
		t.Fatal("accepted writable parent")
	}
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(adapter.SocketPath(), 0666); err != nil {
		t.Fatal(err)
	}
	capability, err := adapter.Check(t.Context(), testThread)
	if err != nil || capability.Available || capability.Reason != "untrusted_local_endpoint_or_config" {
		t.Fatalf("Check writable socket = %+v, %v", capability, err)
	}
	if err := os.Chmod(adapter.SocketPath(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(adapter.SocketPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(configPath, adapter.SocketPath()); err != nil {
		t.Fatal(err)
	}
	capability, err = adapter.Check(t.Context(), testThread)
	if err != nil || capability.Available || capability.Reason != "untrusted_local_endpoint_or_config" {
		t.Fatalf("Check symlink socket = %+v, %v", capability, err)
	}
}

func TestRegisteringAnotherThreadPreservesExistingBinding(t *testing.T) {
	adapter, _ := newProtocolAdapter(t, new(protocolServer))
	request := registeredRequest(t, adapter)
	config := adapter.Config()
	config.ThreadIDs = append(config.ThreadIDs, "019a7b01-1234-7123-8123-123456789abd")
	updated, err := codexreturn.New(config)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := updated.Enqueue(t.Context(), request)
	if err != nil || receipt.State != codexreturn.StateQueued {
		t.Fatalf("Enqueue after unrelated registration = %+v, %v", receipt, err)
	}
}
