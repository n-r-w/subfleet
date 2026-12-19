// Package chat defines managed conversation admission and native delivery facts.
package chat

import (
	"errors"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Handle status, command kinds and receipt dispositions.
const (
	Starting = "starting"
	Ready    = "ready"
	Working  = "working"
	Failed   = "failed"
	Released = "released"
	Create   = "create"
	Open     = "open"
	Send     = "send"
	Rename   = "rename"
	Admitted = "admitted"
	Done     = "completed"
)

// Admission failures preserve the distinction between conflicts and unavailable work.
var (
	ErrUnknown     = errors.New("not a managed conversation")
	ErrConflict    = errors.New("operation ID was used for another intent")
	ErrUnavailable = errors.New("conversation is not available for this operation")
)

// State separates handle readiness from the outcome of an instruction.
type State struct {
	Stopping   bool
	ID         string
	Epoch      int64
	Version    execution.Version
	Status     string
	Delivery   execution.Attempt
	Outcome    mo.Option[execution.Outcome]
	Diagnostic string
	Blocked    bool
	Controls   Controls
	Queue      []Message
	Active     mo.Option[Action]
}

// CanSend permits direct corrections without releasing a held queue.
func (s State) CanSend() bool {
	return !s.Stopping && s.Active.IsNone() && (s.Status == Ready || s.Status == Released && !s.Blocked)
}

// ReadyIdle requires a live idle handle, not just a recoverable chat.
func (s State) ReadyIdle() bool {
	return !s.Stopping && s.Status == Ready && s.Active.IsNone()
}

// CanOpen excludes lost continuity and live handles.
func (s State) CanOpen() bool {
	return !s.Stopping && !s.Blocked && (s.Status == Failed || s.Status == Released)
}

// InFlight includes admitted input before native acceptance.
func (s State) InFlight() bool { return s.Status == Working }

// HasWork includes launch and native actions as well as an unfinished turn.
// Stop covers this work even when a fence is already installed.
func (s State) HasWork() bool {
	return s.Status == Starting || s.InFlight() || s.Active.IsSome()
}

// Title bounds the first nonblank line without altering the message.
func (m Message) Title() string {
	const imageTitle = "Image"
	line, _, _ := strings.Cut(strings.TrimSpace(m.Text), "\n")
	if line == "" {
		return imageTitle
	}
	const maxTitle = 96
	runes := []rune(strings.TrimSpace(line))
	return string(runes[:min(len(runes), maxTitle)])
}

// Intent identifies a single request across browser retries.
type Intent struct{ ID, Kind, Target, Digest string }

// Receipt identifies admission independently of native acceptance.
type Receipt struct {
	Members                   []branch.Result
	Images                    []Image
	Delivery                  execution.Attempt
	OperationID, TaskID, Kind string
	Epoch, AttemptID          int64
	Disposition, Diagnostic   string
	ItemID, Revision          int64
	RunID, Text               string
}

// Item is a chronological update to a stable per-attempt message or verified call.
type Item struct {
	// Native tool metadata is not evidence of a verified daemon call.
	ToolID, ToolSubject                          string
	ToolArgs                                     map[string]any
	ToolFailed                                   bool
	Images                                       []Image
	MessageID                                    int64
	AttemptID                                    int64
	ID, Text, CallID, Tool, TargetID, Diagnostic string
	Delivery                                     execution.Attempt
	Delta                                        bool
}
