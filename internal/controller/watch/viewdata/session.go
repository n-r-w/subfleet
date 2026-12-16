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
	Code           string
	Message        string
	Uncertain      bool
	MayHaveEffects mo.Option[bool]
}

// AttachHint identifies a live tmux target associated with a session when present.
type AttachHint struct {
	PaneID     string
	SocketPath string
}

// Session holds the read-only summary projected into the watch session list and journal header.
type Session struct {
	ID             string
	OrchestratorID string
	LocalSessionID string
	Initiator      string
	Agent          string
	Backend        string
	BackendAgent   mo.Option[string]
	Model          mo.Option[string]
	Thinking       mo.Option[string]
	Description    string
	CWD            string
	PhysicalCWD    string
	Status         SessionStatus
	WriteFault     mo.Option[WriteFault]
	AttachHint     mo.Option[AttachHint]
	LastEventSeq   int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
