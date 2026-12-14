package workflow

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// ActivationText presents the full activation result for inclusion with a task.
type ActivationText func(workflow.Run) (string, error)

// Catalog supplies current workflow availability for an ordinary follow-up.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
}

// ProjectDirResolver records the physical and Git identities of a standalone task.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(string) (string, error)
	ResolveGitCommonDir(context.Context, string) (mo.Option[string], error)
}

// Repository scopes access by optional session ID and commits starts and revision changes atomically.
type Repository interface {
	Started(context.Context, mo.Option[string], string) (mo.Option[Record], error)
	Read(context.Context, mo.Option[string], string) (mo.Option[Record], error)
	Find(context.Context, mo.Option[string], string) ([]Candidate, error)
	Current(context.Context, string) (runID mo.Option[string], deferred bool, err error)
	Create(context.Context, mo.Option[string], session.Origin, string, workflow.Run) (bool, error)
	Save(context.Context, mo.Option[string], Record, workflow.Event, mo.Option[workflow.Run]) (bool, error)
}

// Record binds a saved run to its original initiating agent and workspace.
type Record struct {
	Origin session.Origin
	Run    workflow.Run
}

// Candidate identifies a task awaiting explicit selection.
type Candidate struct {
	ID, WorkflowID, StageID, CWD string
	UpdatedAt                    time.Time
}
