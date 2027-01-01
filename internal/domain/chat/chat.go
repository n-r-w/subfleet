// Package chat defines managed conversation admission and native delivery facts.
package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"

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
	Compact  = "compact"
	Admitted = "admitted"
	Done     = "completed"
)

// Durable title provenance values classify how a managed chat received its current title.
const (
	TitleSourceNone      = ""
	TitleSourceFallback  = "fallback"
	TitleSourceGenerated = "generated"
	TitleSourceManual    = "manual"
)

// Admission failures preserve the distinction between conflicts and unavailable work.
var (
	// ErrArchived blocks managed commands while the conversation is in Archive.
	ErrArchived    = errors.New("managed conversation is archived")
	ErrUnknown     = errors.New("not a managed conversation")
	ErrConflict    = errors.New("operation ID was used for another intent")
	ErrUnavailable = errors.New("conversation is not available for this operation")
)

// ErrReservedCompact directs ordinary prompt callers to the dedicated operation.
var ErrReservedCompact = errors.New("use the compact action instead of sending /compact as a prompt")

// compactCommand is the reserved leading command token.
const compactCommand = "/compact"

// HasCompactPrefix reports whether the first token is the reserved command.
func HasCompactPrefix(text string) bool {
	fields := strings.Fields(text)
	return len(fields) != 0 && strings.EqualFold(fields[0], compactCommand)
}

// State separates handle readiness from the outcome of an instruction.
type State struct {
	ContextUsage mo.Option[execution.ContextUsage] // Last reported footprint across handle releases.
	SessionUsage mo.Option[execution.SessionUsage] // Cumulative backend-reported usage across handle releases.
	// Stopping reports whether a stop fence currently blocks new operations.
	Stopping bool
	// ID is the managed conversation's global identifier.
	ID string
	// Epoch identifies the current handle generation.
	Epoch int64
	// Version fences updates by committed revision and attempt ID.
	Version execution.Version
	// Status is the current handle lifecycle status constant.
	Status string
	// Delivery tracks acceptance progress of the active attempt.
	Delivery execution.Attempt
	// Outcome holds the terminal outcome once the latest attempt settles.
	Outcome mo.Option[execution.Outcome]
	// StoppedBy identifies the requester only for a stopped attempt.
	StoppedBy mo.Option[string]
	// Diagnostic preserves the latest failure or lifecycle detail text.
	Diagnostic string
	// Blocked reports that continuity is lost and the conversation cannot resume or accept sends.
	Blocked bool
	// ClosedToCorrections fences new corrections while the original target drains.
	ClosedToCorrections bool
	// Controls holds queued messages, pause state, capabilities, and desired model selection.
	Controls Controls
	// Queue holds pending messages awaiting dispatch in FIFO order.
	Queue []Message
	// Active holds the in-flight steer or native command when present.
	Active mo.Option[Action]
	// Compaction identifies the admitted native compaction, if any.
	Compaction mo.Option[string]
	// ConfiguredSelection holds the immutable static baseline preset from configuration, hydrated on read.
	ConfiguredSelection mo.Option[Selection]
	// LaunchFailed reports whether the latest failure occurred while the chat was still starting.
	LaunchFailed bool
}

// CanCompact reports whether this snapshot permits a new compaction.
func (s State) CanCompact() bool {
	return !s.Stopping && s.Controls.Capabilities.Compact && s.Compaction.IsNone() &&
		(s.Active.IsNone() || s.InFlight()) &&
		(s.Status == Ready || s.InFlight() || (!s.Blocked && s.Status == Released))
}

// Compacting reports whether compaction occupies a ready handle.
func (s State) Compacting() bool { return s.Status == Ready && s.Compaction.IsSome() }

// ReadyForCompaction reports whether the actor can start the admitted compaction.
func (s State) ReadyForCompaction() bool {
	return !s.Stopping && s.Compacting() && s.Active.IsNone()
}

// pendingStart identifies an admitted direct turn waiting for its handle to become ready.
func (s State) pendingStart() bool { return s.Status == Starting && s.Delivery == execution.Preparing }

// CanSend permits a direct turn between replies or reserves the first input of an opening chat.
func (s State) CanSend() bool {
	if s.UnavailableSelection() {
		return false
	}
	return s.releasableIdle() || !s.Blocked && s.Status == Starting && !s.pendingStart() &&
		!s.Stopping && s.Active.IsNone() && s.Compaction.IsNone()
}

// releasableIdle permits work that requires a live idle handle or a released chat that can reopen.
func (s State) releasableIdle() bool {
	return s.ReadyIdle() || !s.Stopping && !s.Blocked && s.Status == Released &&
		s.Active.IsNone() && s.Compaction.IsNone()
}

// ReadyIdle requires a live idle handle, not just a recoverable chat.
func (s State) ReadyIdle() bool {
	return !s.Stopping && s.Status == Ready && s.Active.IsNone() && s.Compaction.IsNone()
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
	return s.Status == Starting || s.InFlight() || s.Active.IsSome() || s.Compaction.IsSome()
}

// StopPreparing marks a managed launch in a Stop snapshot.
func (s State) StopPreparing() bool { return s.Status == Starting }

// HasStoppableWork excludes launches with neither input nor compaction.
func (s State) HasStoppableWork() bool {
	return s.HasWork() && (!s.StopPreparing() || s.Delivery == execution.Preparing || s.Compaction.IsSome())
}

// NeedsRelease includes idle handles that may still be resident.
func (s State) NeedsRelease() bool { return s.HasWork() || s.Status == Ready }

// RetainedCleared reports verified managed cleanup after restore.
func (s State) RetainedCleared() bool { return s.Status == Failed || s.Status == Released }

// Fault pins a live failure to the last observed conversation.
type Fault struct {
	// ID identifies the managed chat.
	ID string
	// Version fences the failure to its attempt and revision.
	Version execution.Version
	// Diagnostic explains why execution is blocked.
	Diagnostic string
}

// Overlay preserves independent writer changes at the same version.
func (f Fault) Overlay(state State) (State, bool) {
	if f.ID == "" || f.ID != state.ID || f.Version != state.Version {
		return state, false
	}
	state.Status, state.Blocked, state.Diagnostic = Failed, true, f.Diagnostic
	return state, true
}

// Title bounds the first nonblank line to a generous word-aware limit without altering the message.
func (m Message) Title() string {
	const imageTitle = "Image"
	line, _, _ := strings.Cut(strings.TrimSpace(m.Text), "\n")
	if line == "" {
		return imageTitle
	}
	const maxTitle = 256
	runes := []rune(strings.TrimSpace(line))
	if len(runes) <= maxTitle {
		return string(runes)
	}
	// Back off to the preceding whitespace boundary when maxTitle splits a word.
	cut := maxTitle
	if !unicode.IsSpace(runes[cut]) {
		for cut > 0 && !unicode.IsSpace(runes[cut-1]) {
			cut--
		}
	}
	if trimmed := strings.TrimRightFunc(string(runes[:cut]), unicode.IsSpace); trimmed != "" {
		return trimmed
	}
	return string(runes[:maxTitle])
}

// Intent identifies a single request across browser retries.
type Intent struct {
	// ID is the caller-supplied idempotency operation key.
	ID string
	// Kind is the managed operation constant requested.
	Kind string
	// Target identifies the conversation or task targeted by the request.
	Target string
	// Digest fingerprints the request payload to detect conflicting retries.
	Digest string
}

// ForCorrection binds the mutation digest to its target without changing the submitting operation ID.
func (i Intent) ForCorrection(id string) Intent {
	if id != "" {
		const targetSeparator = "\x00correction\x00"
		digest := sha256.Sum256([]byte(i.Digest + targetSeparator + id))
		i.Digest = hex.EncodeToString(digest[:])
	}
	return i
}

// Receipt identifies admission independently of native acceptance.
type Receipt struct {
	// Members holds per-member outcomes for stop receipts.
	Members []branch.Result
	// Binding is the resolved invocation for an initial commit or versioned Steer hydration.
	Binding mo.Option[PromptBinding]
	// AcceptedAtMS is the original server acceptance time, absent for legacy submissions.
	AcceptedAtMS mo.Option[int64]
	// EditRevision identifies the saved Steer version on commit or hydration.
	EditRevision mo.Option[int64]
	// AdmissionCursor and PlacementCursor locate a submission independently of transport progress.
	AdmissionCursor, PlacementCursor int64
	// QueueRevision accompanies an initial pending Queue commit.
	QueueRevision int64
	// InitialTitleAttempt records the attempt ID that first persisted a fallback title in this commit.
	// This internal commit fact is never persisted in managed_operations or exposed to clients.
	InitialTitleAttempt int64
	// Hydrated marks a pending Steer receipt with its saved body, including explicitly empty fields.
	Hydrated bool
	// Images holds metadata for accepted image attachments.
	Images []Image
	// Delivery reports the attempt's acceptance state.
	Delivery execution.Attempt
	// OperationID, TaskID, and Kind identify the admitted operation and target task.
	OperationID, TaskID, Kind string
	// Epoch and AttemptID identify the handle generation and attempt assigned to the request.
	Epoch, AttemptID int64
	// Disposition and Diagnostic record the admission outcome and any detail message.
	Disposition, Diagnostic string
	// ItemID and Revision identify the affected queued message when applicable.
	ItemID, Revision int64
	// RunID and Text hold the workflow run ID and message text associated with the receipt.
	RunID, Text string
}

// Item is a chronological update to a stable per-attempt message or verified call.
type Item struct {
	// InterruptedAnswerID links a terminal outcome to its unfinished answer in this attempt.
	InterruptedAnswerID mo.Option[string]
	// ToolID and ToolSubject identify the native tool invocation and its subject.
	// Native tool metadata is not evidence of a verified daemon call.
	ToolID, ToolSubject string
	// ToolServer identifies the canonical MCP server when known.
	ToolServer string
	// ToolOutput contains normalized payload text when it differs from raw Text.
	ToolOutput string
	// ToolArgs holds decoded native tool call arguments when present.
	ToolArgs map[string]any
	// ToolBackground marks a running tool call that has moved to the background.
	ToolBackground bool
	// NestedTools records child observations under the parent tool ID.
	NestedTools execution.NestedTools
	// ToolFailed reports whether the tool invocation returned an error.
	ToolFailed bool
	// Images holds metadata for images attached to the message item.
	Images []Image
	// MessageID identifies the queued or user message associated with this item.
	MessageID int64
	// AttemptID identifies the attempt that produced this item.
	AttemptID int64
	// ID, Text, CallID, Tool, TargetID, and Diagnostic carry item identity, content, call linkage, and error text.
	ID, Text, CallID, Tool, TargetID, Diagnostic string
	// Delivery reports the attempt's acceptance state at the time of the item.
	Delivery execution.Attempt
	// Delta reports whether Text is an incremental chunk to append to the item.
	Delta bool
}
