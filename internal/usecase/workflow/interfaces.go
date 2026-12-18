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
	Activation func(workflow.Run) (string, error)
	FollowUp   func(runID string) string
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
	SessionID      mo.Option[string]
	OrchestratorID mo.Option[string]
}

// Successor pairs a replacement run with the task description to record on it.
type Successor struct {
	Run         workflow.Run
	Description string
}

// LivePublisher signals committed workflow activity without retiring execution faults.
type LivePublisher interface {
	WorkflowCommitted(sessionID mo.Option[string])
}

// Change selects a canonical event and whether it counts as resident activity.
type Change struct {
	Event    workflow.Event
	Resident bool
}

// Repository scopes access by owner and commits starts and revision changes atomically.
type Repository interface {
	Read(context.Context, Owner, string) (mo.Option[Record], error)
	Find(context.Context, Owner, mo.Option[string]) ([]Candidate, error)
	Current(context.Context, string) (runID mo.Option[string], deferred bool, err error)
	Create(context.Context, Owner, Record, Change) (bool, error)
	Save(context.Context, Owner, Record, Change, mo.Option[Successor]) (bool, error)
}

// Record binds a saved run to its original initiating agent, workspace, and task description.
type Record struct {
	Origin      delegation.Origin
	Description string
	Run         workflow.Run
}

// Candidate identifies a task awaiting explicit selection.
type Candidate struct {
	ID, WorkflowID, StageID, CWD, Description string
	UpdatedAt                                 time.Time
}
