package hubprotocol_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
)

func TestNewEnvelopeIncludesRoutingAndAggregateMetadata(t *testing.T) {
	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	from := identity.NewHubID()
	to := identity.NewHubID()
	value, err := hubprotocol.NewEnvelope(from, to, hubprotocol.MessageTaskProgress, "task-1", "trace-1", 4, map[string]string{"status": "running"}, now)
	if err != nil {
		t.Fatalf("NewEnvelope: %v", err)
	}
	if value.Version != hubprotocol.Version || value.Type != string(hubprotocol.MessageTaskProgress) || value.FromHubID != from || value.ToHubID != to {
		t.Fatalf("envelope metadata = %#v", value)
	}
	if value.AggregateID != "task-1" || value.AggregateRevision != 4 || !value.SentAt.Equal(now) {
		t.Fatalf("envelope routing metadata = %#v", value)
	}
	var payload map[string]string
	if err := json.Unmarshal(value.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload["status"] != "running" {
		t.Fatalf("payload = %#v", payload)
	}
}
