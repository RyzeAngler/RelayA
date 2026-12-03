package agentruntime

import (
	"errors"
	"time"
)

var (
	ErrInvalidBackgroundService    = errors.New("invalid background service")
	ErrBackgroundServiceNotFound   = errors.New("background service not found")
	ErrBackgroundServiceConflict   = errors.New("background service conflict")
	ErrProcessConfirmationRequired = errors.New("explicit process termination confirmation required")
	ErrProcessIdentityChanged      = errors.New("process identity changed or is protected")
)

type BackgroundService struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Command    string     `json:"command"`
	Args       []string   `json:"args"`
	WorkingDir string     `json:"working_dir"`
	PortHint   int        `json:"port_hint"`
	Status     string     `json:"status"`
	PID        int        `json:"pid"`
	PGID       int        `json:"pgid"`
	StartedAt  *time.Time `json:"started_at"`
	LastError  string     `json:"last_error"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// DiscoveredProcess carries a short-lived, scanner-issued identity, not authority
// to kill an arbitrary PID. Protected processes remain visible for diagnosis.
type DiscoveredProcess struct {
	PID              int       `json:"pid"`
	ParentPID        int       `json:"parent_pid"`
	Name             string    `json:"name"`
	Executable       string    `json:"executable"`
	ScriptPath       string    `json:"script_path,omitempty"`
	Arguments        []string  `json:"arguments"`
	ArgumentsKnown   bool      `json:"arguments_known"`
	ArgumentsError   string    `json:"arguments_error,omitempty"`
	StartedAt        time.Time `json:"started_at"`
	Identity         string    `json:"identity"`
	CanTerminate     bool      `json:"can_terminate"`
	ProtectionReason string    `json:"protection_reason,omitempty"`
	Ports            []int     `json:"ports"`
	PortsKnown       bool      `json:"ports_known"`
	PortError        string    `json:"port_error,omitempty"`
	RuntimeSeconds   int64     `json:"runtime_seconds"`
}
