package processcmd_test

import (
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
)

func TestNativeCommandPreparationPreservesArgsEnvironmentAndMultilineStdin(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"space value", `quote"%!^&`, "multi\nline"}
	command := exec.Command(executable, args...)
	input := strings.NewReader("multi\nline prompt % ! ^ & \"\n")
	command.Stdin = input
	command.Env = []string{"NATIVE=preserved"}
	original := append([]string(nil), command.Args...)
	if err := processcmd.Prepare(command); err != nil {
		t.Fatal(err)
	}
	if command.Path != executable || !reflect.DeepEqual(command.Args, original) || command.Stdin != input || !reflect.DeepEqual(command.Env, []string{"NATIVE=preserved"}) {
		t.Fatal("native executable changed by batch adaptation")
	}
	if err := processcmd.Prepare(nil); err == nil {
		t.Fatal("nil command accepted")
	}
}
