package drivers

import (
	"reflect"
	"testing"
)

func TestWindowsCatalogPrefersExecutableSuffixesToPosixShim(t *testing.T) {
	got := executableSuffixesForOS([]string{"PATHEXT=.COM;.EXE;.BAT;.CMD;.CUSTOM"}, "windows")
	want := []string{".cmd", ".exe", ".bat", ".com", ".custom", ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Windows executable search order=%q", got)
	}
	if got := executableSuffixesForOS(nil, "linux"); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("Unix executable suffixes=%q", got)
	}
}
