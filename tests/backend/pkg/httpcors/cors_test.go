package httpcors_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/httpcors"
)

func TestSingleOriginCORS(t *testing.T) {
	const origin = "http://127.0.0.1:34567"
	wrap, err := httpcors.New(origin)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, method, origin string
		status               int
		called               bool
	}{
		{"matching GET", "GET", origin, 200, true},
		{"matching preflight", "OPTIONS", origin, 204, false},
		{"native client", "GET", "", 200, true},
		{"foreign GET", "GET", "https://evil.example", 403, false},
		{"foreign preflight", "OPTIONS", "http://127.0.0.1:34568", 403, false},
		{"null origin", "GET", "null", 403, false},
		{"trailing slash mismatch", "GET", origin + "/", 403, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			}))
			r := httptest.NewRequest(tc.method, "/api/v1/health", nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			r.Header.Set("Access-Control-Request-Method", "GET")
			r.Header.Set("Access-Control-Request-Headers", "authorization, last-event-id")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || called != tc.called {
				t.Fatalf("status=%d called=%t; want %d %t", w.Code, called, tc.status, tc.called)
			}
			want := ""
			if tc.origin == origin {
				want = origin
			}
			if got := w.Header().Get("Access-Control-Allow-Origin"); got != want || got == "*" {
				t.Fatalf("CORS origin=%q want %q", got, want)
			}
			if tc.status == 204 && !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
				t.Fatal("preflight must permit Bearer header")
			}
		})
	}
}

func TestCORSRejectsUnsupportedPreflightAndMultipleOrigins(t *testing.T) {
	wrap, err := httpcors.New("http://localhost:5173")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"method", "header", "multiple origins", "empty first origin"} {
		t.Run(kind, func(t *testing.T) {
			r := httptest.NewRequest("OPTIONS", "/api", nil)
			r.Header.Set("Origin", "http://localhost:5173")
			switch kind {
			case "method":
				r.Header.Set("Access-Control-Request-Method", "TRACE")
			case "header":
				r.Header.Set("Access-Control-Request-Headers", "x-foreign-header")
			case "empty first origin":
				r.Header.Set("Origin", "")
				r.Header.Add("Origin", "https://foreign.example")
			case "multiple origins":
				r.Header.Add("Origin", "https://foreign.example")
			}
			w := httptest.NewRecorder()
			wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected handler invocation") })).ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status=%d", w.Code)
			}
		})
	}
}

func TestCORSRequiresExactLoopbackOrigin(t *testing.T) {
	for _, origin := range []string{"", "*", "null", "file:///tmp/ui", "https://example.com", "http://127.0.0.1:1234/", "http://user@localhost:5173", "http://localhost:5173?x=1", "http://localhost:5173#x"} {
		if _, err := httpcors.New(origin); err == nil {
			t.Errorf("accepted invalid origin %q", origin)
		}
	}
	for _, origin := range []string{"http://127.0.0.1:1234", "http://localhost:5173", "http://[::1]:5173"} {
		if _, err := httpcors.New(origin); err != nil {
			t.Errorf("rejected local origin %q: %v", origin, err)
		}
	}
}

func TestPreflightChecksEveryHeaderLineAndExactMethodBeforeGrantingOrigin(t *testing.T) {
	const origin = "http://localhost:5173"
	wrap, err := httpcors.New(origin)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, secondHeader string
		want                       int
	}{
		{"cache validation", "GET", "If-None-Match, IF-MATCH", http.StatusNoContent},
		{"second line forbidden", "GET", "X-Forbidden", http.StatusForbidden},
		{"method list injection", "GET, HEAD", "If-None-Match", http.StatusForbidden},
		{"lowercase method", "get", "If-None-Match", http.StatusForbidden},
		{"missing method", "", "If-None-Match", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodOptions, "/api", nil)
			r.Header.Set("Origin", origin)
			r.Header.Set("Access-Control-Request-Method", tc.method)
			r.Header.Add("Access-Control-Request-Headers", "Authorization")
			r.Header.Add("Access-Control-Request-Headers", tc.secondHeader)
			w := httptest.NewRecorder()
			wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("preflight reached API") })).ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d want=%d", w.Code, tc.want)
			}
			if !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Origin") {
				t.Fatal("missing Vary: Origin")
			}
			if tc.want == http.StatusForbidden && w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("rejected preflight granted CORS")
			}
			if tc.want == http.StatusNoContent && (w.Header().Get("Access-Control-Allow-Origin") != origin || !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "If-None-Match")) {
				t.Fatal("valid cache preflight missing grants")
			}
		})
	}
}
