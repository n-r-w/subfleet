// Package execution persists session state.
package execution

import (
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Service owns session records in the shared database.
type Service struct {
	db          *sqlite.Service
	assignments AssignmentWriter
}

var (
	_ executionuc.StopRepository    = (*Service)(nil)
	_ mcp.CallJournal               = (*Service)(nil)
	_ executionuc.ManagedRepository = (*Service)(nil)
	_ executionuc.SessionRepository = (*Service)(nil)
)

// New opens the session repository on the daemon pools.
func New(db *sqlite.Service, assignments AssignmentWriter) *Service {
	return &Service{
		db:          db,
		assignments: assignments,
	}
}
