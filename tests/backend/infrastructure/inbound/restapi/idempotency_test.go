package restapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/restapi"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

type blockingFacade struct {
	restapi.DesktopFacade
	firstEntered chan struct{}
	releaseFirst chan struct{}
	secondDone   chan struct{}
}

func (f *blockingFacade) UpdateConnectionKey(ctx context.Context, key string) (application.ConnectionView, error) {
	if key == "first-key" {
		close(f.firstEntered)
		<-f.releaseFirst
		return application.ConnectionView{Enabled: true}, nil
	}
	close(f.secondDone)
	return application.ConnectionView{Enabled: true}, nil
}

func TestDesktopRESTDifferentIdempotencyKeysDoNotBlockEachOther(t *testing.T) {
	fixture := newFixture(t)
	facade := &blockingFacade{
		firstEntered: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		secondDone:   make(chan struct{}),
	}
	server := restapi.New(
		restapi.Config{Token: testToken, AppVersion: "test", ProtocolVersion: "1"},
		facade,
		fixture.store,
		eventbus.New(),
	)

	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		firstDone <- doAuthorized(t, server.Handler(), http.MethodPatch, "/api/v1/connection", []byte(`{"key":"first-key"}`), map[string]string{
			"Content-Type":    "application/json",
			"Idempotency-Key": "key-alpha",
		})
	}()

	select {
	case <-facade.firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("first request did not enter handler")
	}

	secondResponse := doAuthorized(t, server.Handler(), http.MethodPatch, "/api/v1/connection", []byte(`{"key":"second-key"}`), map[string]string{
		"Content-Type":    "application/json",
		"Idempotency-Key": "key-beta",
	})
	assertEnvelopeCode(t, secondResponse, http.StatusOK, 0)

	select {
	case <-facade.secondDone:
	default:
		t.Fatal("second request did not run while first key was blocked")
	}

	close(facade.releaseFirst)
	assertEnvelopeCode(t, <-firstDone, http.StatusOK, 0)
}

func TestDesktopRESTTeamOrderSupportsPresenceStatusSort(t *testing.T) {
	fixture := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, time.August, 24, 11, 0, 0, 0, time.UTC)

	offlinePerson, offlineDevice, offlineHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	if err := fixture.store.UpsertPerson(ctx, profile.Person{ID: offlinePerson, DisplayName: "AAA Offline Member", Timezone: "UTC", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert offline person: %v", err)
	}
	if err := fixture.store.UpsertDevice(ctx, profile.Device{ID: offlineDevice, PersonID: offlinePerson, Name: "Offline Mac", Hostname: "offline", OS: "darwin", Arch: "arm64", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert offline device: %v", err)
	}
	if err := fixture.store.UpsertHub(ctx, profile.Hub{ID: offlineHub, DeviceID: offlineDevice, Name: "Offline RelayA", Address: "10.0.0.3", Port: 9090, AppVersion: "test", ProtocolVersion: "1", Status: "offline", NetworkStatus: "disconnected", UpdatedAt: now.Add(time.Hour)}); err != nil {
		t.Fatalf("upsert offline hub: %v", err)
	}
	if err := fixture.store.UpsertAgent(ctx, agent.Endpoint{ID: identity.NewAgentID(), DeviceID: offlineDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Status: "offline", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert offline agent: %v", err)
	}

	descResp := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/team/members?sort=-presence_status,-last_seen_at", nil, nil)
	descEnv := assertEnvelopeCode(t, descResp, http.StatusOK, 0)
	var descData struct {
		Items []struct {
			PersonID       string `json:"person_id"`
			PresenceStatus string `json:"presence_status"`
		} `json:"items"`
	}
	decodeData(t, descEnv, &descData)
	if len(descData.Items) < 2 || descData.Items[0].PresenceStatus != "online" || descData.Items[len(descData.Items)-1].PresenceStatus != "offline" {
		t.Fatalf("descending presence sort = %+v, want online before offline", descData.Items)
	}

	ascResp := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/team/members?sort=presence_status,-last_seen_at", nil, nil)
	ascEnv := assertEnvelopeCode(t, ascResp, http.StatusOK, 0)
	var ascData struct {
		Items []struct {
			PersonID       string `json:"person_id"`
			PresenceStatus string `json:"presence_status"`
		} `json:"items"`
	}
	decodeData(t, ascEnv, &ascData)
	if len(ascData.Items) < 2 || ascData.Items[0].PresenceStatus != "offline" {
		t.Fatalf("ascending presence sort = %+v, want offline first", ascData.Items)
	}
}
