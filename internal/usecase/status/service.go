// Package status serves owner-scoped session status queries and long-polling turn waits.
package status

import (
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Service reads owner-scoped committed session views overlaid with live write faults.
type Service struct {
	repo    SessionReader
	claimer DeliveryClaimer
	live    LiveObserver
	// shutdown interrupts outstanding wait observations.
	shutdown <-chan struct{}
	now      func() time.Time
}

var (
	_ mcp.Status         = (*Service)(nil)
	_ hook.SessionStatus = (*Service)(nil)
)

// New constructs the status query and wait service.
func New(
	repo SessionReader,
	claimer DeliveryClaimer,
	live LiveObserver,
	shutdown <-chan struct{},
	now func() time.Time,
) *Service {
	return &Service{
		repo:     repo,
		claimer:  claimer,
		live:     live,
		shutdown: shutdown,
		now:      now,
	}
}
