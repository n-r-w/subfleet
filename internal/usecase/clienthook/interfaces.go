// Package clienthook orchestrates provider-neutral client-side lifecycle hooks.
package clienthook

import (
	"context"
	"time"

	"github.com/samber/mo"
)

const (
	// NoCheckpoint marks a conversation that has not yet processed any compaction checkpoint.
	NoCheckpoint int64 = -1
)

// ConversationState tracks the Subfleet token and compaction cursor for one client conversation.
type ConversationState struct {
	InstructionDigest  string
	OrchestratorToken  string
	LastCheckpointStep int64
	UpdatedAt          time.Time
}

// SessionStartRequest carries inputs sent to the daemon's hook session-start endpoint.
type SessionStartRequest struct {
	SessionID mo.Option[string]
	CWD       string
}

// SessionStartResponse carries startup credentials and catalogs returned by the daemon.
type SessionStartResponse struct {
	OrchestratorInstructions string
	OrchestratorToken        string
	Subagents                []Subagent
	Workflows                []Workflow
}

// RestoreRequest carries inputs sent to the daemon's hook restore endpoint.
type RestoreRequest struct {
	SessionID         mo.Option[string]
	OrchestratorToken string
}

// RestoreResponse carries active workflow and subagent state returned by the daemon.
type RestoreResponse struct {
	OrchestratorInstructions string
	OrchestratorToken        string
	Sessions                 []SubagentStatus
	Subagents                []Subagent
	WorkflowRun              mo.Option[WorkflowRun]
	Workflows                []Workflow
}

// Subagent describes one permitted subagent role in hook catalogs.
type Subagent struct {
	Name        string
	Description string
}

// Workflow describes one permitted workflow definition in hook catalogs.
type Workflow struct {
	ID          string
	Description string
}

// SubagentStatus describes an existing child session restored after compaction.
type SubagentStatus struct {
	SessionID   string
	Agent       string
	Status      string
	Description string
}

// WorkflowRun describes an active workflow run restored after compaction.
type WorkflowRun struct {
	RunID        string
	WorkflowID   string
	Revision     int64
	Status       string
	SharedPrompt string
	Stage        WorkflowStage
	Guidance     string
}

// WorkflowStage describes the active stage of a restored workflow run.
type WorkflowStage struct {
	ID          string
	Final       bool
	Goal        string
	Prompt      string
	Transitions []WorkflowEdge
}

// WorkflowEdge describes an outgoing transition from a workflow stage.
type WorkflowEdge struct {
	To      string
	Type    string
	Grounds []WorkflowGround
}

// WorkflowGround describes one allowed ground for a workflow transition.
type WorkflowGround struct {
	ID   string
	When string
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=clienthook -build_constraint=!integration

// DaemonClient invokes Subfleet daemon hook endpoints.
type DaemonClient interface {
	SessionStart(ctx context.Context, req SessionStartRequest) (SessionStartResponse, error)
	Restore(ctx context.Context, req RestoreRequest) (RestoreResponse, error)
}

// StateStore persists local conversation bindings and compaction cursors.
type StateStore interface {
	Load(conversationID string) (ConversationState, error)
	SaveSessionStart(conversationID, token, digest string) error
	UpdateToken(conversationID, token string) error
	SetCheckpoint(conversationID string, step int64) error
}

// CheckpointReader detects the latest compaction checkpoint step in a transcript source.
type CheckpointReader interface {
	LatestCheckpointStep(sourcePath string) (int64, bool, error)
}
