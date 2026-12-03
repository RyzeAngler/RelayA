package agentruntime

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

// ContextSynced is owned by Studio and must never be accepted from a driver.
const ContextSynced EventType = "context_synced"

type contextSyncReceipt struct {
	ConsensusDigest   string `json:"consensus_digest"`
	CoveredThroughSeq *int64 `json:"covered_through_seq"`
}

// NewContextSynced records the snapshot confirmed by a successful native turn.
func NewContextSynced(digest string, coveredThroughSeq int64, nativeID string) (NormalizedStreamEvent, error) {
	if !validContextDigest(digest) || coveredThroughSeq < 0 || strings.TrimSpace(nativeID) == "" {
		return NormalizedStreamEvent{}, errors.New("context receipt requires a SHA-256 digest, cutoff and native session")
	}
	raw, err := json.Marshal(contextSyncReceipt{ConsensusDigest: digest, CoveredThroughSeq: &coveredThroughSeq})
	if err != nil {
		return NormalizedStreamEvent{}, err
	}
	return NormalizedStreamEvent{Type: ContextSynced, ProviderSessionID: nativeID, RawJSON: raw}, nil
}

// ContextSyncedDigest confirms only a valid receipt for this native session and
// persisted cursor. Unrecognized or malformed metadata cannot confirm delivery.
func ContextSyncedDigest(event NormalizedStreamEvent, nativeID string, coveredThroughSeq int64) (string, bool) {
	if event.Type != ContextSynced || strings.TrimSpace(nativeID) == "" || event.ProviderSessionID != nativeID {
		return "", false
	}
	if !json.Valid(event.RawJSON) {
		return "", false
	}
	var receipt contextSyncReceipt
	decoder := json.NewDecoder(bytes.NewReader(event.RawJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&receipt); err != nil {
		return "", false
	}
	if !validContextDigest(receipt.ConsensusDigest) || receipt.CoveredThroughSeq == nil {
		return "", false
	}
	if *receipt.CoveredThroughSeq < 0 || *receipt.CoveredThroughSeq != coveredThroughSeq {
		return "", false
	}
	return receipt.ConsensusDigest, true
}

func validContextDigest(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(digest)
	return err == nil && hex.EncodeToString(decoded) == digest
}
