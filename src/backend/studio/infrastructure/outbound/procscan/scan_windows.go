//go:build windows

package procscan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

// Owner SID and creation time are read from the OS, never from a command-line
// claim. Windows external processes remain read-only: their Job ownership is
// unknown, so killing a PID cannot guarantee safe process-tree containment.
func (s *Scanner) platformSnapshot(ctx context.Context) ([]observation, string, error) {
	script := `$ErrorActionPreference='Stop';$owner=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value;$items=@(Get-CimInstance Win32_Process | ForEach-Object { if ($_.ExecutablePath) { $sid=Invoke-CimMethod -InputObject $_ -MethodName GetOwnerSid -ErrorAction SilentlyContinue; if ($sid.Sid -eq $owner) { $started='';if ($_.CreationDate) {$started=$_.CreationDate.ToUniversalTime().ToString('o')};[PSCustomObject]@{PID=$_.ProcessId;ParentPID=$_.ParentProcessId;Executable=$_.ExecutablePath;CommandLine=[string]$_.CommandLine;Started=$started;Owner=$sid.Sid} } } });[PSCustomObject]@{Owner=$owner;Items=$items}|ConvertTo-Json -Compress -Depth 4`
	output, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil, "", fmt.Errorf("scan Windows processes: %w", err)
	}
	return windowsObservations(output)
}

func windowsObservations(output []byte) ([]observation, string, error) {
	var payload struct {
		Owner string
		Items []struct {
			PID, ParentPID                          int
			Executable, CommandLine, Started, Owner string
		}
	}
	if err := json.Unmarshal(output, &payload); err != nil {
		return nil, "", fmt.Errorf("decode Windows processes: %w", err)
	}
	result := make([]observation, 0, len(payload.Items))
	for _, item := range payload.Items {
		var err error
		var started time.Time
		if item.Started != "" {
			started, err = time.Parse(time.RFC3339Nano, item.Started)
			if err != nil {
				continue
			}
		}
		var args []string
		if item.CommandLine != "" {
			args, err = windows.DecomposeCommandLine(item.CommandLine)
			if err != nil {
				continue
			}
		}
		script := ""
		if len(args) > 1 && filepath.IsAbs(args[1]) {
			script, err = filepath.EvalSymlinks(args[1])
			if err != nil {
				if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
					continue
				}
				return nil, "", err
			}
		}
		result = append(result, observation{Script: script, Arguments: args, PID: item.PID, ParentPID: item.ParentPID, Executable: item.Executable,
			Started: item.Started, StartedAt: started, Owner: item.Owner, PGID: 0})
	}
	return result, payload.Owner, nil
}

func platformTerminate(_ context.Context, _ observation) error {
	return fmt.Errorf("external Windows process termination is unavailable without verified Job ownership")
}
