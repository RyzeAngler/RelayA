//go:build windows

package procscan

import "testing"

func TestWindowsProcessSnapshotAcceptsNullCreationAndCommandLine(t *testing.T) {
	rows, owner, err := windowsObservations([]byte(`{"Owner":"self","Items":[{"PID":7,"ParentPID":1,"Executable":"C:\\tools\\dsh.exe","CommandLine":null,"Started":null,"Owner":"self"},{"PID":8,"Executable":"C:\\tools\\agy.exe","CommandLine":"","Started":"invalid","Owner":"self"}]}`))
	if err != nil || owner != "self" || len(rows) != 1 || rows[0].Started != "" || len(rows[0].Arguments) != 0 {
		t.Fatalf("nullable process fields aborted snapshot: %+v %q %v", rows, owner, err)
	}
	if protectionReason(rows[0], nil) == "" {
		t.Fatal("null creation identity became terminable")
	}
}
