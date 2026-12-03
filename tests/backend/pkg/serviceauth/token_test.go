package serviceauth_test

import (
	"os"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/serviceauth"
)

func TestPrivateTokenInputConsumesEnvironmentAndRejectsIncompleteOrOversizedLines(t *testing.T) {
	for _, tc := range []struct{ name, line, want string }{
		{"private line", "private-token\n", "private-token"},
		{"first line only", "first\nsecond\n", "first"},
		{"maximum", strings.Repeat("x", 4096) + "\n", strings.Repeat("x", 4096)},
		{"empty", "\n", ""}, {"missing newline", "incomplete", ""},
		{"oversized", strings.Repeat("x", 4097) + "\n", ""},
		{"embedded control", "secret\r\n", ""}, {"whitespace", "secret token\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SUXUAN_API_TOKEN", "hub-secret")
			t.Setenv("SUXUAN_STUDIO_API_TOKEN", "studio-secret")
			for _, name := range []string{"SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"} {
				t.Setenv(name, "development-secret")
			}
			got, err := serviceauth.Load(strings.NewReader(tc.line), "SUXUAN_STUDIO_API_TOKEN", true)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got=%q err=%v want=%q", got, err, tc.want)
			}
			for _, name := range []string{"SUXUAN_API_TOKEN", "SUXUAN_STUDIO_API_TOKEN", "SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"} {
				if _, present := os.LookupEnv(name); present {
					t.Fatalf("credential %s remains inherited", name)
				}
			}
		})
	}
}

func TestDevelopmentTokenSelectsItsServiceThenRemovesBothCredentials(t *testing.T) {
	for _, name := range []string{"SUXUAN_API_TOKEN", "SUXUAN_STUDIO_API_TOKEN"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SUXUAN_API_TOKEN", "hub-secret")
			t.Setenv("SUXUAN_STUDIO_API_TOKEN", "studio-secret")
			want := os.Getenv(name)
			got, err := serviceauth.Load(nil, name, false)
			if err != nil || got != want {
				t.Fatalf("got=%q err=%v", got, err)
			}
			if os.Getenv("SUXUAN_API_TOKEN") != "" || os.Getenv("SUXUAN_STUDIO_API_TOKEN") != "" {
				t.Fatal("management credential remains inherited")
			}
		})
	}
}
