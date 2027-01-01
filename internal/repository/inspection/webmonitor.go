package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/repository/taskroot"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Web session projection columns.
const (
	webSessionLaunchColumns = `, s.driver_launch_json, coalesce(s.managed_agent_json,'')<>'',
 EXISTS(SELECT 1 FROM managed_calls w WHERE w.caller_session=s.id AND w.caller_attempt=` + viewrow.PromptAttempt + `
 AND w.caller_prompt=s.prompt_number AND ` + outstandingWait + `)`
)

// GetWebSession reads one session together with its canonical root project identity.
func (s *Service) GetWebSession(
	ctx context.Context,
	sessionID string,
) (_ webmonitor.SessionRecord, _ bool, err error) {
	var record webmonitor.SessionRecord
	var found bool
	err = s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		var readErr error
		record, found, readErr = snapshot.webSession(ctx, sessionID)
		return readErr
	})
	return record, found, err
}

// webSession reads the session and its root memory policy from one snapshot.
func (s *readSnapshot) webSession(ctx context.Context, id string) (webmonitor.SessionRecord, bool, error) {
	rows, err := s.tx.QueryContext(ctx, webSessionQuery(), id, id)
	record, found, err := readWebSession(id, rows, err)
	if err != nil || !found {
		return record, false, err
	}
	record.MemoryEligible, err = s.sessionMemoryEligible(ctx, record.RootOrchestratorID)
	return record, err == nil, err
}

// sessionMemoryEligible applies the authoritative managed-root memory policy.
func (s *readSnapshot) sessionMemoryEligible(ctx context.Context, rootID string) (bool, error) {
	root, err := s.memoryRoot(ctx, rootID)
	value, ok := root.Get()
	return ok && !value.MemoryExcluded, err
}

// webSessionQuery loads one session row with its root project identity and launch state.
func webSessionQuery() string {
	return `WITH RECURSIVE ` + taskroot.SessionRootOriginCTE + `
SELECT ` + webSessionBaseColumns() + webSessionLaunchColumns + viewrow.CurrentResult + `
JOIN roots rt ON rt.session_id = s.id
JOIN orchestrators so ON so.id = s.orchestrator_id
WHERE s.id = ?`
}

// readWebSession closes rows and decodes the first session record if present.
func readWebSession(sessionID string, rows *sql.Rows, queryErr error) (_ webmonitor.SessionRecord, _ bool, err error) {
	err = queryErr
	if err != nil {
		return webmonitor.SessionRecord{}, false, fmt.Errorf("query web session %s: %w", sessionID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	if !rows.Next() {
		return webmonitor.SessionRecord{}, false, rows.Err()
	}
	record, err := scanWebSession(rows)
	if err != nil {
		return webmonitor.SessionRecord{}, false, fmt.Errorf("scan web session %s: %w", sessionID, err)
	}
	return record, true, rows.Err()
}

// ReadWebEventPage reads one bounded ascending page of committed session events.
func (s *Service) ReadWebEventPage(
	ctx context.Context,
	query webmonitor.WebEventQuery,
) ([]execution.HistoryEvent, error) {
	return s.ReadEventPage(ctx, operator.EventQuery(query))
}
