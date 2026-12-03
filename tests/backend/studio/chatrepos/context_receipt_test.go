package chatrepos_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestContextReceiptValidatesDigestNativeCursorAndOwnedEvent(t *testing.T) {
	digest := strings.Repeat("a", 64)
	event, err := agentruntime.NewContextSynced(digest, 4, "native")
	must(t, err)
	if got, ok := agentruntime.ContextSyncedDigest(event, "native", 4); !ok || got != digest {
		t.Fatalf("valid receipt rejected: %q %t", got, ok)
	}
	for _, invalid := range []struct {
		name string
		edit func(*agentruntime.NormalizedStreamEvent)
	}{
		{"type", func(e *agentruntime.NormalizedStreamEvent) { e.Type = agentruntime.RawUsage }},
		{"native", func(e *agentruntime.NormalizedStreamEvent) { e.ProviderSessionID = "other" }},
		{"cursor", func(e *agentruntime.NormalizedStreamEvent) {
			e.RawJSON = json.RawMessage(`{"consensus_digest":"` + digest + `","covered_through_seq":5}`)
		}},
		{"missing cursor", func(e *agentruntime.NormalizedStreamEvent) {
			e.RawJSON = json.RawMessage(`{"consensus_digest":"` + digest + `"}`)
		}},
		{"invalid digest", func(e *agentruntime.NormalizedStreamEvent) {
			e.RawJSON = json.RawMessage(`{"consensus_digest":"invalid","covered_through_seq":4}`)
		}},
		{"trailing JSON", func(e *agentruntime.NormalizedStreamEvent) { e.RawJSON = append(e.RawJSON, []byte(` {}`)...) }},
		{"unknown field", func(e *agentruntime.NormalizedStreamEvent) {
			e.RawJSON = json.RawMessage(`{"consensus_digest":"` + digest + `","covered_through_seq":4,"other":true}`)
		}},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			copy := event
			copy.RawJSON = append(json.RawMessage{}, event.RawJSON...)
			invalid.edit(&copy)
			if _, ok := agentruntime.ContextSyncedDigest(copy, "native", 4); ok {
				t.Fatal("invalid receipt confirmed delivery")
			}
		})
	}
	if _, ok := agentruntime.ContextSyncedDigest(event, "", 4); ok {
		t.Fatal("empty native session confirmed delivery")
	}
	zero, err := agentruntime.NewContextSynced(digest, 0, "native")
	must(t, err)
	if _, ok := agentruntime.ContextSyncedDigest(zero, "native", 0); !ok {
		t.Fatal("explicit zero cutoff was rejected")
	}
	zero.RawJSON = json.RawMessage(`{"consensus_digest":"` + digest + `"}`)
	if _, ok := agentruntime.ContextSyncedDigest(zero, "native", 0); ok {
		t.Fatal("missing cutoff was mistaken for an explicit zero")
	}
	for _, input := range []struct {
		digest string
		cursor int64
		native string
	}{{"", 4, "native"}, {strings.Repeat("A", 64), 4, "native"}, {strings.Repeat("z", 64), 4, "native"}, {digest, -1, "native"}, {digest, 4, ""}, {digest, 4, " "}} {
		if _, err := agentruntime.NewContextSynced(input.digest, input.cursor, input.native); err == nil {
			t.Fatalf("invalid constructor input accepted: %+v", input)
		}
	}
}
