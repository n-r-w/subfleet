// Package inspection projects committed sessions and their ordered activity for readers.
package inspection

import (
	"database/sql"

	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Service reads durable projections from the query-only pool.
type Service struct {
	reader *sql.DB
}

var (
	_ session.ViewReader                = (*Service)(nil)
	_ status.SessionReader              = (*Service)(nil)
	_ operator.SessionQueryRepository   = (*Service)(nil)
	_ webmonitor.SessionQueryRepository = (*Service)(nil)
)

// New constructs an inspection repository on the daemon's SQLite reader.
func New(reader *sql.DB) *Service {
	return &Service{reader: reader}
}
