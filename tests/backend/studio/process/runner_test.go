package process_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	daemonprocess "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/process"
)

func TestDaemonProcessFixture(t *testing.T) {
	if os.Getenv("SUXUAN_DAEMON_ENV_FIXTURE") != "1" {
		return
	}
	data, _ := json.Marshal(map[string]string{"hub": os.Getenv("SUXUAN_API_TOKEN"), "studio": os.Getenv("SUXUAN_STUDIO_API_TOKEN"), "native": os.Getenv("SUXUAN_DAEMON_NATIVE")})
	if err := os.WriteFile(os.Args[len(os.Args)-1], data, 0600); err != nil {
		os.Exit(2)
	}
	time.Sleep(time.Hour)
}

func TestDaemonRunnerStripsBothManagementTokensAndPreservesNativeEnvironment(t *testing.T) {
	t.Setenv("SUXUAN_API_TOKEN", "hub-secret")
	t.Setenv("SUXUAN_STUDIO_API_TOKEN", "studio-secret")
	t.Setenv("SUXUAN_DAEMON_NATIVE", "preserved")
	t.Setenv("SUXUAN_DAEMON_ENV_FIXTURE", "1")
	runner, err := daemonprocess.NewRunner(100*time.Millisecond, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "environment.json")
	handle, err := runner.Start(t.Context(), agentruntime.BackgroundService{Command: executable, Args: []string{"-test.run=^TestDaemonProcessFixture$", "--", marker}, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := handle.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	var values map[string]string
	for {
		data, err := os.ReadFile(marker)
		if err == nil {
			if err := json.Unmarshal(data, &values); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not expose its environment")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if values["hub"] != "" || values["studio"] != "" || values["native"] != "preserved" {
		t.Fatal("daemon inherited management credentials or lost native environment")
	}
}

func TestDaemonRunnerDetectsIPv6LoopbackPortConflict(t *testing.T) {
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer listener.Close()
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := daemonprocess.NewRunner(100*time.Millisecond, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Start(t.Context(), agentruntime.BackgroundService{Command: "must-not-launch", WorkingDir: t.TempDir(), PortHint: port}); err == nil || err.Error() != "background service port is already in use" {
		t.Fatalf("IPv6 listener not detected before launch: %v", err)
	}
}
