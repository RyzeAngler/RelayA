package restapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStudioOversizedJSONReturns413IncludingTrailingInput(t *testing.T) {
	for _, body := range []string{
		`{"name":"` + strings.Repeat("x", 1<<20) + `"}`,
		`{"name":"valid"}` + strings.Repeat(" ", 1<<20),
	} {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:19199/api/studio/v1/projects", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		newServer(t, nil).Handler().ServeHTTP(w, r)
		if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), `"code":10001`) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	}
}
