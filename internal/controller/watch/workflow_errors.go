package watch

import (
	"fmt"
	"strconv"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// errorsDue schedules another independent refresh of recent workflow failures.
type errorsDue struct{}

// errorCollection carries one result from the scoped workflow error window.
type errorCollection struct {
	// failures holds the fetched workflow errors when err is nil.
	failures []viewdata.WorkflowError
	// err reports a failed workflow errors query.
	err error
}

// errorPane shows one recent failure with its own operation and attribution.
type errorPane struct {
	workflowPane[viewdata.WorkflowError]
}

// sameFailure compares recorded values because the error window has no record IDs.
func sameFailure(a, b *viewdata.WorkflowError) bool {
	return a.OccurredAt.Equal(b.OccurredAt) && a.Operation == b.Operation && a.Message == b.Message &&
		a.Initiator.Equal(b.Initiator) &&
		a.PhysicalCWD.Equal(b.PhysicalCWD) &&
		a.RunID.Equal(b.RunID) &&
		a.SessionID.Equal(b.SessionID)
}

// count distinguishes a successful empty refresh from pending or stale data.
func (p *errorPane) count() string {
	const pending, unavailable = "…", "!"
	switch {
	case p.err != nil:
		return unavailable
	case !p.loaded:
		return pending
	default:
		return strconv.Itoa(len(p.items))
	}
}

// details shows the original failure even when no session or run was created.
func (p *errorPane) details(width int) []string {
	const (
		pending     = " Loading errors…"
		empty       = " No workflow errors"
		unavailable = " Errors unavailable"
		heading     = "%d/%d %s"
		initiator   = "Initiator "
		directory   = "Directory "
		run         = "Run "
		session     = "Session "
	)
	if len(p.items) == 0 {
		switch {
		case p.err != nil:
			return theme.WrapDetails([]string{unavailable, diagnosticLine(p.err)}, width)
		case !p.loaded:
			return []string{pending}
		default:
			return []string{empty}
		}
	}
	f := &p.items[p.index]
	fields := []string{
		fmt.Sprintf(heading, p.index+1, len(p.items), f.Operation),
		f.OccurredAt.Format(time.RFC3339Nano),
	}
	if v, ok := f.Initiator.Get(); ok {
		fields = append(fields, initiator+v)
	}
	if v, ok := f.PhysicalCWD.Get(); ok {
		fields = append(fields, directory+v)
	}
	if v, ok := f.RunID.Get(); ok {
		fields = append(fields, run+v)
	}
	if v, ok := f.SessionID.Get(); ok {
		fields = append(fields, session+v)
	}
	return theme.WrapDetails(append(fields, f.Message), width)
}
