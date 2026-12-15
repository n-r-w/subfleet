// Package status serves owner-scoped session status queries and long-polling turn waits.
package status

import (
	"time"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
)

// Service reads owner-scoped committed session views overlaid with live write faults.
type Service struct {
	repo SessionReader
	live LiveObserver
	now  func() time.Time
}

var (
	_ mcp.StatusUsecase  = (*Service)(nil)
	_ hook.SessionStatus = (*Service)(nil)
)

// New constructs the status query and wait service.
func New(repo SessionReader, live LiveObserver, now func() time.Time) *Service {
	return &Service{
		repo: repo,
		live: live,
		now:  now,
	}
}
