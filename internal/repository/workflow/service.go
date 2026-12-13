// Package workflow stores workflow runs in the daemon's SQLite database.
package workflow

import (
	"github.com/n-r-w/subfleet/internal/repository/session"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// Service owns workflow SQL on the shared pools.
type Service struct{ db *sqlite.Service }

// Service persists and locates owner-scoped tasks.
var (
	_ usecase.Repository       = (*Service)(nil)
	_ session.AssignmentWriter = (*Service)(nil)
)

// New binds run persistence to the daemon database.
func New(db *sqlite.Service) *Service { return &Service{db: db} }
