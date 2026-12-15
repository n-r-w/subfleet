package watch

import (
	"fmt"
	"strconv"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// errorsDue schedules another independent refresh of recent workflow failures.
type errorsDue struct{}

// errorCollection carries one result from the scoped workflow error window.
type errorCollection struct {
	failures []operator.WorkflowError
	err      error
}

// errorPane shows one recent failure with its own operation and attribution.
type errorPane struct {
	workflowPane[operator.WorkflowError]
}

// sameFailure compares recorded values because the error window has no record IDs.
func sameFailure(a, b *operator.WorkflowError) bool {
	return a.OccurredAt.Equal(b.OccurredAt) && a.Operation == b.Operation && a.Message == b.Message &&
		mo.PointerToOption(a.Initiator).Equal(mo.PointerToOption(b.Initiator)) &&
		mo.PointerToOption(a.PhysicalCwd).Equal(mo.PointerToOption(b.PhysicalCwd)) &&
		mo.PointerToOption(a.RunId).Equal(mo.PointerToOption(b.RunId)) &&
		mo.PointerToOption(a.SessionId).Equal(mo.PointerToOption(b.SessionId))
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
	if f.Initiator != nil {
		fields = append(fields, initiator+*f.Initiator)
	}
	if f.PhysicalCwd != nil {
		fields = append(fields, directory+*f.PhysicalCwd)
	}
	if f.RunId != nil {
		fields = append(fields, run+*f.RunId)
	}
	if f.SessionId != nil {
		fields = append(fields, session+*f.SessionId)
	}
	return theme.WrapDetails(append(fields, f.Message), width)
}
