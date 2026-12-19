// Package viewdata defines untagged view-model and response-aggregate types shared by watch presentation layers.
package viewdata

import (
	"time"

	"github.com/samber/mo"
)

// SessionStatus classifies the live runtime state of an observed session.
type SessionStatus string

// Session status values match the Operator session lifecycle labels.
const (
	SessionStarting  SessionStatus = "starting"
	SessionRunning   SessionStatus = "running"
	SessionIdle      SessionStatus = "idle"
	SessionError     SessionStatus = "error"
	SessionSuspended SessionStatus = "suspended"
)

// WriteFault records a live storage diagnostic when a failed write changed state without adding an event.
type WriteFault struct {
	// Code is the machine-readable fault classification.
	Code string
	// Message carries the human-readable diagnostic cause.
	Message string
	// Uncertain reports whether the storage outcome is indeterminate.
	Uncertain bool
	// MayHaveEffects reports whether the failed write may have partially applied.
	MayHaveEffects mo.Option[bool]
}

// Session holds the read-only summary projected into the watch session list and journal header.
type Session struct {
	// ID is the global session identifier used to open its journal stream.
	ID string
	// OrchestratorID identifies the owning orchestrator instance.
	OrchestratorID string
	// LocalSessionID is the owner-local session label displayed alongside OrchestratorID.
	LocalSessionID string
	// Initiator is the caller role that started the session.
	Initiator string
	// Agent is the Subfleet subagent role running in the session.
	Agent string
	// Backend is the underlying CLI backend name.
	Backend string
	// BackendAgent holds the optional backend-specific agent name.
	BackendAgent mo.Option[string]
	// Model holds the optional model identifier.
	Model mo.Option[string]
	// Thinking holds the optional thinking/reasoning level.
	Thinking mo.Option[string]
	// Description is the session task summary.
	Description string
	// CWD is the logical working directory requested for the session.
	CWD string
	// PhysicalCWD is the resolved canonical working directory path.
	PhysicalCWD string
	// Status is the current runtime lifecycle state of the session.
	Status SessionStatus
	// WriteFault holds the active storage write diagnostic, if any.
	WriteFault mo.Option[WriteFault]
	// LastEventSeq is the latest event sequence number reported by the session list.
	LastEventSeq int64
	// CreatedAt is when the session was created.
	CreatedAt time.Time
	// UpdatedAt is when the session summary was last updated.
	UpdatedAt time.Time
}
