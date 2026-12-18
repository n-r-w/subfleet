// Package registration persists owners, verifiers and delegated session identities.
package registration

import (
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

// Service owns registrations in the shared database.
type Service struct {
	db *sqlite.Service
}

var _ orchestrator.Repository = (*Service)(nil)

// New opens the registration repository on the daemon pools.
func New(db *sqlite.Service) *Service {
	return &Service{db: db}
}
