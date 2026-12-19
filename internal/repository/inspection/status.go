package inspection

import (
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Mirror delegation.View.CurrentWithFault before filtering, ordering or paging.
// Full session rows already include the attempt through viewrow.CurrentResult.
const (
	statusSource  = viewrow.CurrentAttempt + faultOverrideJoin
	sessionStatus = `COALESCE(fo.status, CASE
 WHEN s.attempt_id > 1 AND s.outcome IS NOT NULL AND a.stopped_by IS NULL
 AND a.phase IN ('` + string(execution.Preparing) + `','` + string(execution.Dispatching) + `','` +
		string(execution.Queued) + `')
 THEN '` + string(execution.Starting) + `' ELSE s.status END)`
	sessionActive = sessionStatus + ` IN ('` + string(execution.Starting) + `','` + string(execution.Running) + `')`

	faultOverrideJoin = `LEFT JOIN fault_overrides fo
 ON fo.session_id = s.id AND fo.expected_revision = s.execution_revision AND fo.attempt_id = s.attempt_id`

	emptyFaultOverridesCTE = `fault_overrides(session_id, expected_revision, attempt_id, status) AS (
    SELECT '', -1, -1, '' WHERE 0
)`
)

// buildFaultOverridesCTE renders a fault_overrides CTE from live write-fault overrides and returns its bind args.
func buildFaultOverridesCTE(faults []webmonitor.FaultOverride) (cte string, args []any) {
	if len(faults) == 0 {
		return emptyFaultOverridesCTE, nil
	}
	const faultArgCount = 4
	var b strings.Builder
	b.WriteString("fault_overrides(session_id, expected_revision, attempt_id, status) AS (VALUES ")
	args = make([]any, 0, len(faults)*faultArgCount)
	for i, fault := range faults {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("(?, ?, ?, ?)")
		args = append(args, fault.SessionID, fault.Expected.Revision, fault.Expected.AttemptID, string(fault.Status))
	}
	b.WriteByte(')')
	return b.String(), args
}
