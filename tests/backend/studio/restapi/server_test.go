package restapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
)

type healthChecker struct{ err error }

func (h healthChecker) CheckHealth(context.Context) error { return h.err }

func newServer(t *testing.T, healthError error) *restapi.Server {
	t.Helper()
	s, err := restapi.New(restapi.Config{
		Address: "127.0.0.1:19199", Token: "secret", AllowedOrigin: "http://127.0.0.1:18199",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, healthChecker{healthError}, runtimeFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStudioRESTEnforcesHostOriginAndBearer(t *testing.T) {
	for _, test := range []struct {
		name, method, host, origin, token string
		status                            int
		cors                              bool
	}{
		{"matching GET", "GET", "127.0.0.1:19199", "http://127.0.0.1:18199", "Bearer secret", 200, true},
		{"matching preflight", "OPTIONS", "127.0.0.1:19199", "http://127.0.0.1:18199", "", 204, true},
		{"mismatching origin", "GET", "127.0.0.1:19199", "http://127.0.0.1:18198", "Bearer secret", 403, false},
		{"mismatching preflight", "OPTIONS", "127.0.0.1:19199", "http://evil.test", "", 403, false},
		{"invalid Host", "GET", "evil.test", "http://127.0.0.1:18199", "Bearer secret", 403, false},
		{"missing Bearer", "GET", "127.0.0.1:19199", "http://127.0.0.1:18199", "", 401, true},
		{"wrong Bearer", "GET", "127.0.0.1:19199", "http://127.0.0.1:18199", "Bearer other", 401, true},
		{"native client", "GET", "127.0.0.1:19199", "", "Bearer secret", 200, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequest(test.method, "http://127.0.0.1:19199/api/studio/v1/health", nil)
			request.Host = test.host
			request.Header.Set("Origin", test.origin)
			request.Header.Set("Authorization", test.token)
			if test.method == "OPTIONS" {
				request.Header.Set("Access-Control-Request-Method", "GET")
				request.Header.Set("Access-Control-Request-Headers", "Authorization")
			}
			recorder := httptest.NewRecorder()
			newServer(t, nil).Handler().ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status = %d; body %s", recorder.Code, recorder.Body.String())
			}
			origin := recorder.Header().Get("Access-Control-Allow-Origin")
			if origin == "*" || (test.cors && origin != test.origin) || (!test.cors && origin != "") {
				t.Fatalf("CORS origin = %q", origin)
			}
			if test.status == 200 {
				var envelope struct {
					Code int                              `json:"code"`
					Data struct{ Status, Service string } `json:"data"`
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Code != 0 || envelope.Data.Status != "ok" || envelope.Data.Service != "suxuan-studio" {
					t.Fatalf("health = %+v", envelope)
				}
			}
		})
	}
}

func TestStudioHealthReturnsUnavailableOnDatabaseFailure(t *testing.T) {
	s := newServer(t, errors.New("database closed"))
	r := httptest.NewRequest("GET", "http://127.0.0.1:19199/api/studio/v1/health", nil)
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("database error falsely reported ready: %d %s", w.Code, w.Body.String())
	}
}

func TestStudioSSEHasHeartbeatAndStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequest("GET", "http://127.0.0.1:19199/api/studio/v1/events", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer secret")
	r.Header.Set("Origin", "http://127.0.0.1:18199")
	w := httptest.NewRecorder()
	newServer(t, nil).Handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" || !w.Flushed {
		t.Fatalf("SSE response = %d %+v, flushed %v", w.Code, w.Header(), w.Flushed)
	}
	if w.Body.String() != ": suxuan-studio heartbeat\n\n" {
		t.Fatalf("SSE should only contain transport heartbeat: %q", w.Body.String())
	}
}

func TestStudioRESTRejectsIncompleteConfig(t *testing.T) {
	for _, test := range []struct{ name, address, token, origin string }{
		{"public bind", "0.0.0.0:9091", "secret", "http://127.0.0.1:80"},
		{"zero port", "127.0.0.1:0", "secret", "http://127.0.0.1:80"},
		{"empty token", "127.0.0.1:9091", "", "http://127.0.0.1:80"},
		{"wildcard origin", "127.0.0.1:9091", "secret", "*"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := restapi.New(restapi.Config{Address: test.address, Token: test.token, AllowedOrigin: test.origin, Logger: slog.Default()}, healthChecker{}, runtimeFixture(t))
			if err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}
