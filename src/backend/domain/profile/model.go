// Package profile defines local and remote people, devices, and hubs.
package profile

import (
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

// Person is a human collaborator known to this RelayA node.
type Person struct {
	ID          identity.PersonID
	DisplayName string
	AvatarURI   string
	Timezone    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// LocalProfile identifies the person, device, and hub owned by this process.
type LocalProfile struct {
	PersonID identity.PersonID
	DeviceID identity.DeviceID
	HubID    identity.HubID
}

// Device is a computer owned by a person.
type Device struct {
	ID        identity.DeviceID
	PersonID  identity.PersonID
	Name      string
	Hostname  string
	OS        string
	Arch      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Hub is the long-lived RelayA daemon associated with one device.
type Hub struct {
	ID              identity.HubID
	DeviceID        identity.DeviceID
	Name            string
	Address         string
	Port            int
	AppVersion      string
	ProtocolVersion string
	Status          string
	NetworkStatus   string
	LatencyMS       int
	LastSeenAt      *time.Time
	UpdatedAt       time.Time
}
