package workflow

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// ActivationText formats MCP-facing workflow activation and follow-up guidance for task prompts.
type ActivationText struct {
	Activation func(workflow.Run) (string, error) // Activation renders the full workflow map and current stage.
	FollowUp   func(runID string) string          // FollowUp renders a compact reminder referencing an active run.
}

// Catalog supplies current workflow availability for an ordinary follow-up.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
}

// ProjectDirResolver records the physical and Git identities of a standalone task.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(string) (string, error)
	ResolveGitCommonDir(context.Context, string) (mo.Option[string], error)
}

// Owner identifies either a delegated session or a standalone orchestrator.
type Owner struct {
	SessionID      mo.Option[string] // SessionID scopes ownership to a delegated subagent session.
	OrchestratorID mo.Option[string] // OrchestratorID scopes ownership to a standalone orchestrator.
}

// LivePublisher signals committed workflow activity without retiring execution faults.
type LivePublisher interface {
	WorkflowCommitted(owner mo.Option[string])
}

// Change selects a canonical event and whether it counts as resident activity.
type Change struct {
	CallID   mo.Option[string] // CallID identifies the originating MCP call, if any.
	Event    workflow.Event    // Event is the canonical workflow lifecycle event to persist.
	Resident bool              // Resident marks whether the change counts as resident activity.
}

// Repository scopes access by owner and commits starts and revision changes atomically.
type Repository interface {
	Read(context.Context, Owner, string) (mo.Option[Record], error)
	Find(context.Context, Owner, mo.Option[string]) ([]Candidate, error)
	Current(context.Context, string) (runID mo.Option[string], deferred bool, err error)
	Create(context.Context, Owner, Record, Change) (bool, error)
	Save(context.Context, Owner, Record, Change, mo.Option[workflow.Run]) (bool, error)
}

// Record binds a saved run to its original initiating agent and workspace.
type Record struct {
	Origin delegation.Origin // Origin records the agent and workspace that started the run.
	Run    workflow.Run      // Run holds the persisted workflow run state.
}

// Candidate identifies a task awaiting explicit selection.
type Candidate struct {
	ID          string    // ID is the workflow run identifier.
	WorkflowID  string    // WorkflowID is the workflow definition identifier.
	StageID     string    // StageID is the run's current stage identifier.
	CWD         string    // CWD is the recorded working directory for the run.
	Description string    // Description is the task summary recorded on activation.
	UpdatedAt   time.Time // UpdatedAt is the timestamp of the run's latest update.
}
