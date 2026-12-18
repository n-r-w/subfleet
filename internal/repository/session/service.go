// Package session persists orchestrator and session state.
package session

import (
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// Service owns session records in the shared database.
type Service struct {
	db          *sqlite.Service
	assignments AssignmentWriter
}

// Service provides durable registration and execution storage.
var (
	_ orchestrator.Repository   = (*Service)(nil)
	_ session.SessionRepository = (*Service)(nil)
)

// New opens the session repository on the daemon pools.
func New(db *sqlite.Service, assignments AssignmentWriter) *Service {
	return &Service{
		db:          db,
		assignments: assignments,
	}
}
