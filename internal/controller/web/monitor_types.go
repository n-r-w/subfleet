package web

import (
	"context"
	"errors"
)

// MonitorDemandUsecase replaces the interests owned by a live stream.
type MonitorDemandUsecase interface {
	// ReplaceMonitorDemand accepts a revision before target resolution begins.
	ReplaceMonitorDemand(ctx context.Context, demand MonitorDemand) error
}

// Demand rejection categories identify the response without including selectors in diagnostics.
var (
	ErrUnknownMonitorConnection = errors.New("unknown monitor connection")
	ErrMonitorRevisionConflict  = errors.New("monitor revision is stale or already used")
	ErrInvalidMonitorDemand     = errors.New("invalid monitor demand")
)

// MonitorDemand replaces every interest for its connection at a single revision.
type MonitorDemand struct {
	// ConnectionID identifies the stream that owns the demand.
	ConnectionID string
	// Revision increases with each replacement.
	Revision int64
	// Visible reports whether the page wants active monitoring.
	Visible bool
	// Interests are the requested logical targets.
	Interests []MonitorInterest
}

// MonitorInterest selects an authorized owner and a bounded observation scope.
type MonitorInterest struct {
	// Key identifies the same logical demand across revisions.
	Key string
	// Kind selects the appropriate owner and observation scope.
	Kind MonitorInterestKind
	// ProjectKey identifies a project owner.
	ProjectKey string
	// WorktreeID identifies a selected linked checkout.
	WorktreeID string
	// TaskID identifies a task owner.
	TaskID string
	// SessionID selects one member for task review.
	SessionID string
	// Scope distinguishes project-relative from host paths.
	Scope MonitorScope
	// Path is a browser path selector, not a physical watch root.
	Path string
	// Token authorizes a file through an existing grant.
	Token string
}

// MonitorInterestKind identifies a supported observation scope.
type MonitorInterestKind string

// Monitor interest scopes accepted from the Workbench.
const (
	MonitorListing MonitorInterestKind = "listing"
	MonitorSearch  MonitorInterestKind = "search"
	MonitorFile    MonitorInterestKind = "file"
	MonitorGit     MonitorInterestKind = "git"
	MonitorRow     MonitorInterestKind = "row"
)

// MonitorScope determines which browser policy must admit a path.
type MonitorScope string

// Path interpretation for a monitor listing or file selector.
const (
	MonitorScopeProject MonitorScope = "project"
	MonitorScopeHost    MonitorScope = "host"
)

// MonitorEvent carries cursor-free workspace data for the event's kind.
type MonitorEvent struct {
	// ConnectionID is sent once on opening a monitor feed.
	ConnectionID string
	// Revision identifies the replacement that owns the updated keys.
	Revision int64
	// Items contain changed coverage or dirty state for the revision.
	Items []MonitorItem
	// Removed contains confirmed owner removals.
	Removed []MonitorRemoved
}

// MonitorItem signals coverage and reconciliation for a single key.
type MonitorItem struct {
	// Key identifies one interest in the current revision.
	Key string
	// State describes current observation coverage.
	State MonitorState
	// Dirty requires a fresh authoritative read.
	Dirty bool
	// Reason supplies a machine-readable cause when coverage is degraded.
	Reason string
	// Message supplies diagnostics for the affected owner.
	Message string
}

// MonitorState labels the coverage of an admitted logical interest.
type MonitorState string

// Monitor coverage states exported to the stream.
const (
	MonitorStarting    MonitorState = "starting"
	MonitorReady       MonitorState = "ready"
	MonitorPartial     MonitorState = "partial"
	MonitorUnavailable MonitorState = "unavailable"
)

// MonitorRemoved identifies an owner whose removal was committed.
type MonitorRemoved struct {
	// Kind distinguishes the removed owner identities.
	Kind MonitorRemovedKind
	// ProjectKey identifies a project or checkout owner.
	ProjectKey string
	// WorktreeID selects the removed checkout.
	WorktreeID string
	// TaskID identifies a task or the parent of a removed member.
	TaskID string
	// SessionID identifies a removed task member.
	SessionID string
}

// MonitorRemovedKind identifies an owner type in a committed removal event.
type MonitorRemovedKind string

// Owner identities published after successful removal commits.
const (
	MonitorRemovedProject  MonitorRemovedKind = "project"
	MonitorRemovedCheckout MonitorRemovedKind = "checkout"
	MonitorRemovedTask     MonitorRemovedKind = "task"
	MonitorRemovedMember   MonitorRemovedKind = "member"
)
