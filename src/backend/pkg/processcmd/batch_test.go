package processcmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestBatchQuotingMatchesOfficialCrossSpawnVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/cross-spawn-7.0.6.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct{ Input, Single, Double string }
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		t.Run(vector.Input, func(t *testing.T) {
			if got := batchArgument(vector.Input, false); got != vector.Single {
				t.Fatalf("single quoting differs from primary-source oracle: got=%q want=%q", got, vector.Single)
			}
			if got := batchArgument(vector.Input, true); got != vector.Double {
				t.Fatalf("forwarded quoting differs from primary-source oracle: got=%q want=%q", got, vector.Double)
			}
		})
	}
}

func TestBatchCommandRejectsOnlyUnsafeArgvAndPreservesMetaCharacters(t *testing.T) {
	for _, arg := range []string{"line\nbreak", "line\rbreak", "nul\x00byte"} {
		if _, err := batchCommandLine(`C:\Windows\System32\cmd.exe`, `C:\tools\cli.cmd`, []string{arg}, true); err == nil {
			t.Fatalf("unsafe batch argv accepted: %q", arg)
		}
	}
	line, err := batchCommandLine(`C:\Windows\System32\cmd.exe`, `C:\space path\cli.cmd`, []string{`a "quote" %PATH% ! ^ & | < >`}, true)
	if err != nil || !strings.Contains(line, ` /d /s /v:off /c "`) || !strings.Contains(line, `C:\space^ path\cli.cmd`) {
		t.Fatalf("safe batch arguments rejected or policy missing: %q %v", line, err)
	}
	if _, err := batchCommandLine(`C:\Windows\System32\cmd.exe`, `C:\tools\cli.cmd`, []string{strings.Repeat("x", 8192)}, false); err == nil {
		t.Fatal("cmd.exe length limit silently exceeded")
	}
}

func TestBatchShimDetectionIncludesLocalAndGlobalNpmLaunchers(t *testing.T) {
	if !isNpmShim(`C:\project\node_modules\.bin\dsh.cmd`, nil) {
		t.Fatal("local npm shim not recognized")
	}
	if !isNpmShim(`C:\Users\example\AppData\Roaming\npm\dsh.cmd`, []byte(`@echo off
set dp0=%~dp0
node "%dp0%\node_modules\dsh\bin.js" %*`)) {
		t.Fatal("global npm shim not recognized")
	}
	if isNpmShim(`C:\tools\safe.bat`, []byte("@echo off\necho %*")) {
		t.Fatal("ordinary batch incorrectly quoted as an npm forwarder")
	}
}
