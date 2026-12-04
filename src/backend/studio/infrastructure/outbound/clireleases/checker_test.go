package clireleases

import (
	"context"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPublisherComparison(t *testing.T) {
	for _, tt := range []struct{ installed, latest, want string }{{"codex-cli 1.9.9", "1.10.0", "available"}, {"2.2.0 (Claude Code)", "2.2.0", "current"}, {"1.2.0-beta.2", "1.2.0-beta.1", "ahead"}} {
		called := false
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			called = true
			if r.URL.Host != "registry.npmjs.org" {
				t.Fatalf("unexpected server %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"version":"` + tt.latest + `"}`)), Header: http.Header{}}, nil
		})}
		entry := agentruntime.CatalogEntry{AgentType: agentruntime.Codex, Source: agentruntime.Builtin, Version: tt.installed}
		got, err := (Checker{client}).Check(context.Background(), entry)
		if err != nil || got.Status != tt.want || !called {
			t.Fatalf("%s: %+v %v", tt.installed, got, err)
		}
		called = false
		entry.Source = agentruntime.User
		got, err = (Checker{client}).Check(context.Background(), entry)
		if err != nil || got.Status != "source_unknown" || called {
			t.Fatal("external adapter must have a verified publisher")
		}
	}
}
