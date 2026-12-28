// Package inspection projects committed sessions and their ordered activity for readers.
package inspection

import (
	"database/sql"

	"github.com/n-r-w/subfleet/internal/usecase/terminal"

	workbench "github.com/n-r-w/subfleet/internal/usecase/workbench"

	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Service reads durable projections from the query-only pool.
type Service struct {
	reader *sql.DB
}

// Compile-time assertions for the durable inspection ports.
var (
	_ terminal.SessionOriginReader      = (*Service)(nil)
	_ memory.HistorySource              = (*Service)(nil)
	_ workbench.ReviewOrigins           = (*Service)(nil)
	_ workbench.Inspection              = (*Service)(nil)
	_ executionuc.ViewReader            = (*Service)(nil)
	_ status.SessionReader              = (*Service)(nil)
	_ operator.SessionQueryRepository   = (*Service)(nil)
	_ webmonitor.SessionQueryRepository = (*Service)(nil)
	_ webmonitor.SessionReadSnapshot    = (*readSnapshot)(nil)
)

// New constructs an inspection repository on the daemon's SQLite reader.
func New(reader *sql.DB) *Service {
	return &Service{reader: reader}
}
