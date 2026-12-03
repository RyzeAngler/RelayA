package localrpc_test

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/localrpc"
)

func TestWindowsServicePipesAreIsolatedByDataRootAndService(t *testing.T) {
	root := t.TempDir()
	hub, err := localrpc.ServicePipe(root, "hub")
	if err != nil {
		t.Fatal(err)
	}
	studio, err := localrpc.ServicePipe(root, "studio")
	if err != nil {
		t.Fatal(err)
	}
	other, err := localrpc.ServicePipe(root+"-other", "hub")
	if err != nil {
		t.Fatal(err)
	}
	again, err := localrpc.ServicePipe(strings.ToUpper(root), "hub")
	if err != nil {
		t.Fatal(err)
	}
	if hub == studio || hub == other || hub != again || !strings.HasPrefix(hub, `\\.\pipe\suxuan-hub-`) || len(strings.TrimPrefix(hub, `\\.\pipe\suxuan-hub-`)) != 16 {
		t.Fatalf("pipe isolation failed: hub=%q studio=%q other=%q same=%q", hub, studio, other, again)
	}
	if _, err := localrpc.ServicePipe(root, "unknown"); err == nil {
		t.Fatal("unknown service accepted")
	}
}

func TestWindowsServicePipePreservesUnicodeToMatchDesktopHashing(t *testing.T) {
	root := filepath.Join(strings.ToLower(t.TempDir()), "İΣ")
	got, err := localrpc.ServicePipe(root, "studio")
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(abs))
	want := `\\.\pipe\suxuan-studio-` + hex.EncodeToString(digest[:8])
	if got != want {
		t.Fatalf("Unicode hashing changed: got=%q want=%q", got, want)
	}
}
