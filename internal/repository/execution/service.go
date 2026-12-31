// Package execution persists session state.
package execution

import (
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/workspace"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/status"
)

// Service owns session records in the shared database.
type Service struct {
	db          *sqlite.Service
	assignments AssignmentWriter
}

// Service implements execution persistence and transactional lifecycle and checkout admissions.
var (
	_ lifecycle.StopStore           = (*Service)(nil)
	_ workspace.CheckoutWorkStore   = (*Service)(nil)
	_ executionuc.StopRepository    = (*Service)(nil)
	_ status.DeliveryClaimer        = (*Service)(nil)
	_ mcp.CallJournal               = (*Service)(nil)
	_ executionuc.ManagedRepository = (*Service)(nil)
	_ executionuc.SessionRepository = (*Service)(nil)
	_ chattitleuc.Repository        = (*Service)(nil)
)

// New opens the session repository on the daemon pools.
func New(db *sqlite.Service, assignments AssignmentWriter) *Service {
	return &Service{
		db:          db,
		assignments: assignments,
	}
}
