// Package workflow stores workflow runs in the daemon's SQLite database.
package workflow

import (
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// Service owns workflow SQL on the shared pools.
type Service struct{ db *sqlite.Service }

// Service persists and locates owner-scoped tasks.
var (
	_ operator.RunQueryRepository    = (*Service)(nil)
	_ usecase.Repository             = (*Service)(nil)
	_ executionrepo.AssignmentWriter = (*Service)(nil)
)

// New binds run persistence to the daemon database.
func New(db *sqlite.Service) *Service { return &Service{db: db} }
