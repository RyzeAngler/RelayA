package profile

import (
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
)

// PeerSnapshot is the authenticated presence projection exchanged by two
// RelayA Hubs. Network coordinates stay in the authenticated session metadata;
// this payload contains only the identity and shared Agent capabilities that
// are needed for routing.
type PeerSnapshot struct {
	SnapshotRevision uint64         `json:"snapshot_revision"`
	HubID            identity.HubID `json:"hub_id"`
	Person           PeerPerson     `json:"person"`
	Device           PeerDevice     `json:"device"`
	Agents           []PeerAgent    `json:"agents"`
	GeneratedAt      time.Time      `json:"generated_at"`
}

type PeerPerson struct {
	ID          identity.PersonID `json:"person_id"`
	DisplayName string            `json:"display_name"`
	Timezone    string            `json:"timezone,omitempty"`
}

type PeerDevice struct {
	ID         identity.DeviceID `json:"device_id"`
	Name       string            `json:"name"`
	Hostname   string            `json:"hostname,omitempty"`
	OS         string            `json:"os,omitempty"`
	Arch       string            `json:"arch,omitempty"`
	AppVersion string            `json:"app_version,omitempty"`
}

type PeerAgent struct {
	ID              identity.AgentID   `json:"agent_id"`
	Provider        agent.Provider     `json:"provider"`
	DisplayName     string             `json:"display_name"`
	Version         string             `json:"version"`
	Status          string             `json:"status"`
	Shared          bool               `json:"shared"`
	Capabilities    agent.Capabilities `json:"capabilities"`
	LastHeartbeatAt *time.Time         `json:"last_heartbeat_at,omitempty"`
	ProbeLatencyMS  int                `json:"probe_latency_ms,omitempty"`
}
