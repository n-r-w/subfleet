// Package lifecycle persists Workbench root archive state and coordinates writer-side stop admission.
package lifecycle

import (
	"context"
	"database/sql"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// StopStore shares the lifecycle writer for execution reads and fence writes.
type StopStore interface {
	// ReadLifecycleRoot captures raw owner and lineage evidence.
	ReadLifecycleRoot(context.Context, *sql.Tx, string, bool, bool) (uc.RootWork, error)
	// WriteLifecycleFence persists the approved stop and queue state.
	WriteLifecycleFence(context.Context, *sql.Tx, uc.LifecycleFence) error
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
