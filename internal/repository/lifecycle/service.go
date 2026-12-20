// Package lifecycle persists Workbench root archive state and coordinates writer-side stop admission.
package lifecycle

import (
	"context"
	"database/sql"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// StopStore supplies live execution counts and admits stops using the same writer decision.
type StopStore interface {
	InspectLifecycleWork(context.Context, *sql.Tx, string, bool, bool) (Work, error)
	FenceLifecycleWork(context.Context, *sql.Tx, *Work) error
}

// Work holds the live counts and stopped generations of one root.
type Work struct {
	// Counts count active work, excluding handles merely retaining resources.
	Counts web.ActiveWork
	// Scope captures exact lineage and active execution generations for fencing.
	Scope branch.Scope
	// Members lists handles or reservations that must be released, including idle handles.
	Members []branch.Node
	// NeedsRelease reports whether finalization would leave durable runtime or active work.
	NeedsRelease bool
	// Managed identifies a root with a managed conversation.
	Managed bool
}

// Service reads the shared navigation projection and writes archive state.
type Service struct {
	db    *sqlite.Service
	stops StopStore
}

var _ uc.Store = (*Service)(nil)

// New shares the daemon writer and stop admission owner.
func New(db *sqlite.Service, stops StopStore) *Service {
	return &Service{
		db:    db,
		stops: stops,
	}
}
