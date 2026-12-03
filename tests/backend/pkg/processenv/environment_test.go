package processenv_test

import (
	"reflect"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
)

func TestWithoutManagementTokensPreservesNativeEnvironmentAndInput(t *testing.T) {
	input := []string{"HOME=/native", "PATH=/bin", "SUXUAN_API_TOKEN=hub", "suxuan_studio_api_token=studio", "DSH_HOME=/dsh", "SUXUAN_API_TOKEN=duplicate", "SUXUAN_DEV_API_TOKEN=dev", "VITE_SUXUAN_API_TOKEN=vite-hub", "vite_suxuan_studio_api_token=vite-studio"}
	want := []string{"HOME=/native", "PATH=/bin", "DSH_HOME=/dsh"}
	got := processenv.WithoutManagementTokens(input)
	if !reflect.DeepEqual(got, want) || len(input) != 9 || input[2] != "SUXUAN_API_TOKEN=hub" {
		t.Fatalf("native environment changed or token retained: %q", got)
	}
	got[0] = "changed"
	if input[0] != "HOME=/native" {
		t.Fatal("filtered environment aliases caller input")
	}
}

func TestWithoutManagementTokensInheritsOnlyForNil(t *testing.T) {
	t.Setenv("SUXUAN_API_TOKEN", "secret")
	t.Setenv("SUXUAN_STUDIO_API_TOKEN", "secret")
	t.Setenv("SUXUAN_NATIVE_SENTINEL", "preserved")
	found := false
	for _, value := range processenv.WithoutManagementTokens(nil) {
		if value == "SUXUAN_NATIVE_SENTINEL=preserved" {
			found = true
		}
		if value == "SUXUAN_API_TOKEN=secret" || value == "SUXUAN_STUDIO_API_TOKEN=secret" {
			t.Fatal("inherited token retained")
		}
	}
	if !found || len(processenv.WithoutManagementTokens([]string{})) != 0 {
		t.Fatal("nil and explicitly empty environment inheritance differ from contract")
	}
}
