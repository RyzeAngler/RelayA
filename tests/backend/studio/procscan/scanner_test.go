//go:build unix

package procscan_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/procscan"
)

func TestScannerProcessFixture(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "--scan-fixture" {
		return
	}
	for {
		time.Sleep(time.Second)
	}
}
func fixture(t *testing.T, executable string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Errorf("kill fixture: %v", err)
		}
		err = cmd.Wait()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Errorf("reap fixture: %v", err)
		}
	})
	return cmd
}
func scanner(t *testing.T, paths map[string]string) *procscan.Scanner {
	t.Helper()
	s, err := procscan.New(paths)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func rows(t *testing.T, s *procscan.Scanner) []agentruntime.DiscoveredProcess {
	t.Helper()
	value, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func findPID(rows []agentruntime.DiscoveredProcess, pid int) (agentruntime.DiscoveredProcess, bool) {
	for _, row := range rows {
		if row.PID == pid {
			return row, true
		}
	}
	return agentruntime.DiscoveredProcess{}, false
}
func copyBinary(t *testing.T, directory string) string {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	outPath := filepath.Join(directory, "pi")
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, in)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		t.Fatal(err)
	}
	return outPath
}

func TestScannerExactExecutableRejectsSameNameOtherPath(t *testing.T) {
	known := copyBinary(t, t.TempDir())
	other := copyBinary(t, t.TempDir())
	first := fixture(t, known, "-test.run=TestScannerProcessFixture", "--", "--scan-fixture")
	second := fixture(t, other, "-test.run=TestScannerProcessFixture", "--", "--scan-fixture")
	s := scanner(t, map[string]string{"pi": known})
	discovered := rows(t, s)
	found, ok := findPID(discovered, first.Process.Pid)
	if !ok {
		t.Fatal("trusted native fixture missing")
	}
	if _, ok := findPID(discovered, second.Process.Pid); ok {
		t.Fatal("unrelated same-name executable matched")
	}
	if found.CanTerminate || !strings.Contains(found.ProtectionReason, "active parent") {
		t.Fatalf("active fixture was not protected: %+v", found)
	}
	if err := s.Terminate(context.Background(), found.PID, found.Identity, false); !errors.Is(err, agentruntime.ErrProcessConfirmationRequired) {
		t.Fatalf("confirmation guard: %v", err)
	}
	if err := s.Terminate(context.Background(), found.PID, "forged", true); !errors.Is(err, agentruntime.ErrProcessIdentityChanged) {
		t.Fatalf("identity guard: %v", err)
	}
	if err := s.Terminate(context.Background(), found.PID, found.Identity, true); !errors.Is(err, agentruntime.ErrProcessIdentityChanged) {
		t.Fatalf("protected process guard: %v", err)
	}
	if err := syscall.Kill(first.Process.Pid, 0); err != nil {
		t.Fatalf("protected process was killed: %v", err)
	}
}

func TestScannerPairsTrustedInterpreterWithExactScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	known := filepath.Join(t.TempDir(), "dsh.js")
	other := filepath.Join(t.TempDir(), "dsh.js")
	for _, file := range []string{known, other} {
		if err := os.WriteFile(file, []byte("setInterval(()=>{},1000);\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	first := fixture(t, node, known)
	second := fixture(t, node, other)
	s := scanner(t, map[string]string{"dsh": known})
	discovered := rows(t, s)
	if _, ok := findPID(discovered, first.Process.Pid); !ok {
		t.Fatal("trusted Node script missing")
	}
	if _, ok := findPID(discovered, second.Process.Pid); ok {
		t.Fatal("same-name untrusted Node script matched")
	}
}

func TestScannerManagedPiLauncherResolvesSelectedRelease(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	release := filepath.Join(root, "install", "releases", "1.6.0", "node_modules", ".bin")
	for _, dir := range []string{bin, release} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	launcher := filepath.Join(bin, "pi")
	script := filepath.Join(release, "pi")
	for _, file := range []string{launcher, script} {
		if err := os.WriteFile(file, []byte("setInterval(()=>{},1000);\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "install", "current-version"), []byte("1.6.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	child := fixture(t, node, script)
	s := scanner(t, map[string]string{"pi": launcher})
	if row, ok := findPID(rows(t, s), child.Process.Pid); !ok || row.Name != "pi" {
		t.Fatal("managed Pi release was not resolved through launcher")
	}
}

func TestScannerStaleIssuedIdentityCannotTerminateReplacement(t *testing.T) {
	known := copyBinary(t, t.TempDir())
	first := fixture(t, known, "-test.run=TestScannerProcessFixture", "--", "--scan-fixture")
	s := scanner(t, map[string]string{"pi": known})
	row, ok := findPID(rows(t, s), first.Process.Pid)
	if !ok {
		t.Fatal("fixture missing")
	}
	if err := s.Terminate(context.Background(), os.Getpid(), row.Identity, true); !errors.Is(err, agentruntime.ErrProcessIdentityChanged) {
		t.Fatalf("PID substitution accepted: %v", err)
	}
	if _, err := procscan.New(map[string]string{"node": known}); err == nil {
		t.Fatal("non-whitelisted tool identity accepted")
	}
}

func TestScannerOrphanLauncher(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-3] != "--orphan-launcher" {
		return
	}
	executable, file := os.Args[len(os.Args)-2], os.Args[len(os.Args)-1]
	cmd := exec.Command(executable, "-test.run=TestScannerProcessFixture", "--", "--scan-fixture")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(fmt.Sprint(cmd.Process.Pid)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestScannerConfirmedIdentityTerminatesOnlyOwnedOrphanFixture(t *testing.T) {
	known := copyBinary(t, t.TempDir())
	file := filepath.Join(t.TempDir(), "orphan.pid")
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := exec.Command(source, "-test.run=TestScannerOrphanLauncher", "--", "--orphan-launcher", known, file)
	if output, err := launcher.CombinedOutput(); err != nil {
		t.Fatalf("orphan launcher: %v %s", err, output)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := syscall.Kill(-pid, syscall.SIGKILL)
		if err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Errorf("orphan cleanup: %v", err)
		}
	})
	s := scanner(t, map[string]string{"pi": known})
	row, ok := findPID(rows(t, s), pid)
	if !ok || !row.CanTerminate {
		t.Fatalf("isolated fixture not terminable: %+v", row)
	}
	if err := s.Terminate(context.Background(), pid, row.Identity, true); err != nil {
		t.Fatalf("confirmed fixture termination: %v", err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("confirmed fixture remains: %v", err)
	}
}

func TestScannerDisplaysOSArgumentsWithSensitiveFlagsRedacted(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "dsh.js")
	if err := os.WriteFile(script, []byte("setInterval(()=>{},1000);\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{script, "--label", "a value with spaces", "--api-token", "secret-token", "--api-key=secret-key", "--password", "secret-password", "--model", "safe-model"}
	child := fixture(t, node, args...)
	s := scanner(t, map[string]string{"dsh": script})
	row, ok := findPID(rows(t, s), child.Process.Pid)
	if !ok || !row.ArgumentsKnown || row.ArgumentsError != "" {
		t.Fatalf("OS arguments unavailable: %+v", row)
	}
	if len(row.Arguments) != len(args)+1 {
		t.Fatalf("argument boundaries changed: %q", row.Arguments)
	}
	expected := []string{script, "--label", "a value with spaces", "--api-token", "[redacted]", "--api-key=[redacted]", "--password", "[redacted]", "--model", "safe-model"}
	if !reflect.DeepEqual(row.Arguments[1:], expected) {
		t.Fatalf("unexpected display arguments: %q", row.Arguments)
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-token", "secret-key", "secret-password"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("display leaked %s", secret)
		}
	}
	again, ok := findPID(rows(t, s), child.Process.Pid)
	if !ok || again.Identity != row.Identity {
		t.Fatal("display changed process identity")
	}
	if row.CanTerminate {
		t.Fatal("adding display arguments changed active-process protection")
	}
}

func TestScannerResolvedExecutableAliasRetainsCreationIdentity(t *testing.T) {
	directory := t.TempDir()
	original := copyBinary(t, directory)
	target := filepath.Join(directory, "native-cli-v9")
	if err := os.Rename(original, target); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(directory, "pi")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	child := fixture(t, alias, "-test.run=TestScannerProcessFixture", "--", "--scan-fixture")
	s := scanner(t, map[string]string{"pi": alias})
	row, ok := findPID(rows(t, s), child.Process.Pid)
	if !ok || !row.ArgumentsKnown || strings.Contains(row.ProtectionReason, "creation identity") {
		t.Fatalf("resolved renamed executable lost identity: %+v", row)
	}
}

func TestScannerResolvedRuntimeAliasPairsExactScript(t *testing.T) {
	directory := t.TempDir()
	data, err := os.ReadFile("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(directory, "runtime-v9")
	if err := os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(directory, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := filepath.Join(directory, "native-dsh-entry")
	if err := os.WriteFile(script, []byte("trap 'exit' TERM\nwhile :; do /bin/sleep 1; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	child := fixture(t, target, script)
	s := scanner(t, map[string]string{"dsh": script})
	row, ok := findPID(rows(t, s), child.Process.Pid)
	if !ok || row.Name != "dsh" || !row.ArgumentsKnown {
		t.Fatalf("renamed trusted runtime not paired with script: %+v", row)
	}
}

func TestScannerBrokenExecutableLinksAreAbsentRatherThanFatal(t *testing.T) {
	link := filepath.Join(t.TempDir(), "pi")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), link); err != nil {
		t.Fatal(err)
	}
	s, err := procscan.New(map[string]string{"pi": link})
	if err != nil || len(s.Paths()) != 0 {
		t.Fatalf("dangling PATH identity stopped scanner initialization: %v", err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatalf("absent CLI stopped full scan: %v", err)
	}
}

func TestScannerBrokenPATHLinksDoNotBlockDefaultDiscovery(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"pi", "dsh", "node", "sh"} {
		if err := os.Symlink(filepath.Join(directory, "missing"), filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", directory)
	s, err := procscan.NewDefault()
	if err != nil || len(s.Paths()) != 0 {
		t.Fatalf("dangling PATH link aborted default discovery: paths=%v err=%v", s, err)
	}
}
