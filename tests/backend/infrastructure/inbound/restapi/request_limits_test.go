package restapi_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestHubOversizedMutationReturns413BeforeApplyingChanges(t *testing.T) {
	f := newFixture(t)
	before := struct {
		Revision uint64 `json:"revision"`
	}{}
	decodeData(t, assertEnvelopeCode(t, doAuthorized(t, f.handler, http.MethodGet, "/api/v1/connection", nil, nil), http.StatusOK, 0), &before)
	response := doAuthorized(t, f.handler, http.MethodPatch, "/api/v1/connection", []byte(`{"key":"`+strings.Repeat("x", 9*1024)+`"}`), map[string]string{
		"Content-Type": "application/json", "Idempotency-Key": "oversized-connection",
	})
	assertEnvelopeCode(t, response, http.StatusRequestEntityTooLarge, 10001)
	after := struct {
		Revision uint64 `json:"revision"`
	}{}
	decodeData(t, assertEnvelopeCode(t, doAuthorized(t, f.handler, http.MethodGet, "/api/v1/connection", nil, nil), http.StatusOK, 0), &after)
	if after.Revision != before.Revision {
		t.Fatalf("oversized body changed state: before=%+v after=%+v", before, after)
	}
}
