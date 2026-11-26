package application

import "errors"

// Application sentinel errors shared across Desktop, MCP, Hub wire, and
// execution use cases. Inbound adapters map these sentinels to transport codes.
var (
	ErrNotFound                  = errors.New("resource not found")
	ErrInvalidArgument           = errors.New("invalid argument")
	ErrForbidden                 = errors.New("forbidden")
	ErrRevisionConflict          = errors.New("revision conflict")
	ErrTargetNotFound            = errors.New("target person has no routable device")
	ErrTaskNotRecipient          = errors.New("task recipient does not match local profile")
	ErrTaskAlreadyDecided        = errors.New("task was already accepted or rejected")
	ErrTaskFilesUnavailable      = errors.New("task input files are unavailable")
	ErrExecutionAlreadyStarted   = errors.New("task execution has already started")
	ErrAgentNotFound             = errors.New("agent not found")
	ErrAgentOffline              = errors.New("agent is offline")
	ErrAgentBusy                 = errors.New("agent is busy")
	ErrAgentUnavailable          = errors.New("agent is unavailable")
	ErrAgentNotLocal             = errors.New("agent does not belong to the local device")
	ErrAgentDetectionUnavailable = errors.New("agent detector is unavailable")
	ErrSettingsInvalid           = errors.New("settings are invalid")
	ErrSettingsPathInvalid       = errors.New("settings path is unavailable")
	ErrAvatarInvalid             = errors.New("avatar is invalid")
	ErrConnectionUnavailable     = errors.New("LAN connection manager is unavailable")
	ErrIdempotencyConflict       = errors.New("idempotency key conflict")
	ErrIdempotencyInProgress     = errors.New("idempotency request is still in progress")
	ErrMediaIntegrity            = errors.New("media integrity check failed")
	ErrArtifactNotReady          = errors.New("artifact is not ready")
	ErrArtifactIntegrity         = errors.New("artifact integrity check failed")
	ErrLocalStateLost            = errors.New("local execution state is unavailable")
	ErrSessionMismatch           = errors.New("provider session does not match task attempt")
	ErrSessionNotResumable       = errors.New("provider session is not resumable")
	ErrSessionNotActive          = errors.New("provider session is not active")
	ErrSessionProcessUntracked   = errors.New("provider session process is untracked")
	ErrExecutionLeaseLost        = errors.New("execution lease is no longer owned")
	ErrExecutionNotRunnable      = errors.New("execution attempt is no longer runnable")
)
