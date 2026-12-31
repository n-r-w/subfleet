package suggestions

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// History carries the managed chat identity and its filtered shadow-session input.
type History struct {
	Title         string                       // Sanitized seed for a new epoch.
	ProjectKey    string                       // Canonical project for prompt selection.
	Cursor        int64                        // Last included settlement cursor, unchanged on an empty delta.
	LatestTurnID  int64                        // Latest attempt, zero before the first turn.
	LatestOutcome mo.Option[execution.Outcome] // Absent for an open or missing turn.
	Turns         []string                     // Filtered snapshots in chronological order.
}
