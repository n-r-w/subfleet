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
	// InstructionDigest is the hex SHA-256 digest of the last delivered orchestrator instructions.
	InstructionDigest string
	// OrchestratorToken is the daemon-issued token bound to this conversation.
	OrchestratorToken string
	// LastCheckpointStep is the highest compaction checkpoint step already restored.
	LastCheckpointStep int64
	// UpdatedAt records when the stored conversation state was last written.
	UpdatedAt time.Time
}

// SessionStartRequest carries inputs sent to the daemon's hook session-start endpoint.
type SessionStartRequest struct {
	// SessionID identifies an existing delegated session when bound.
	SessionID mo.Option[string]
	// CWD is the trimmed working directory of the client conversation.
	CWD string
}

// SessionStartResponse carries startup credentials and catalogs returned by the daemon.
type SessionStartResponse struct {
	// OrchestratorInstructions holds optional operator-configured orchestrator guidance.
	OrchestratorInstructions string
	// OrchestratorToken is the newly issued token for a top-level session, if any.
	OrchestratorToken string
	// Subagents lists permitted subagent roles for the caller.
	Subagents []Subagent
	// Workflows lists permitted workflow definitions for the caller.
	Workflows []Workflow
}

// RestoreRequest carries inputs sent to the daemon's hook restore endpoint.
type RestoreRequest struct {
	// SessionID identifies an existing delegated session when bound.
	SessionID mo.Option[string]
	// OrchestratorToken authenticates a top-level session restore request.
	OrchestratorToken string
}

// RestoreResponse carries active workflow and subagent state returned by the daemon.
type RestoreResponse struct {
	// OrchestratorInstructions holds optional operator-configured orchestrator guidance.
	OrchestratorInstructions string
	// OrchestratorToken is the orchestrator token to include in restored context.
	OrchestratorToken string
	// Sessions lists existing child subagent sessions to report after compaction.
	Sessions []SubagentStatus
	// Subagents lists permitted subagent roles for the caller.
	Subagents []Subagent
	// WorkflowRun holds the active workflow run to resume, if present.
	WorkflowRun mo.Option[WorkflowRun]
	// Workflows lists permitted workflow definitions for the caller.
	Workflows []Workflow
}

// Subagent describes one permitted subagent role in hook catalogs.
type Subagent struct {
	// Name is the configured subagent role identifier.
	Name string
	// Description summarizes the role for the caller.
	Description string
}

// Workflow describes one permitted workflow definition in hook catalogs.
type Workflow struct {
	// ID is the workflow definition identifier.
	ID string
	// Description summarizes the workflow for the caller.
	Description string
}

// SubagentStatus describes an existing child session restored after compaction.
type SubagentStatus struct {
	// SessionID is the unique identifier of the child session.
	SessionID string
	// Agent is the subagent role name of the child session.
	Agent string
	// Status is the current lifecycle status string of the child session.
	Status string
	// Description is the optional short task description for the child session.
	Description string
}

// WorkflowRun describes an active workflow run restored after compaction.
type WorkflowRun struct {
	// RunID identifies the active workflow run.
	RunID string
	// WorkflowID identifies the workflow definition being executed.
	WorkflowID string
	// Revision is the current optimistic concurrency revision of the run.
	Revision int64
	// Status is the current lifecycle status of the workflow run.
	Status string
	// SharedPrompt is the workflow-level prompt shared across stages.
	SharedPrompt string
	// Stage is the currently active workflow stage.
	Stage WorkflowStage
	// Guidance holds optional daemon-supplied continuation guidance.
	Guidance string
}

// WorkflowStage describes the active stage of a restored workflow run.
type WorkflowStage struct {
	// ID identifies the stage within the workflow definition.
	ID string
	// Final reports whether the stage is terminal.
	Final bool
	// Goal states the objective of the stage.
	Goal string
	// Prompt holds the stage-specific instructions.
	Prompt string
	// Transitions lists the allowed outgoing transitions from this stage.
	Transitions []WorkflowEdge
}

// WorkflowEdge describes an outgoing transition from a workflow stage.
type WorkflowEdge struct {
	// To is the target stage ID.
	To string
	// Type classifies the transition kind.
	Type string
	// Grounds lists the optional grounds justifying this transition.
	Grounds []WorkflowGround
}

// WorkflowGround describes one allowed ground for a workflow transition.
type WorkflowGround struct {
	// ID identifies the transition ground.
	ID string
	// When describes the condition under which the ground applies.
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
