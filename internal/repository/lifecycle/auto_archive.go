package lifecycle

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

const (
	// activeRootsCTE selects active (unarchived) root metadata from the fleet or scoped roots CTE.
	activeRootsCTE = `active_roots AS (
  SELECT id,configuration,initialized_at_ms,restored_at_ms,standalone
  FROM roots
  WHERE archived_at_ms IS NULL
 )`

	// fleetRunKeysCTE resolves all workflow runs associated with active fleet roots.
	fleetRunKeysCTE = `task_runs(task_id,id) AS (
  SELECT o.task_id,w.id
  FROM workflow_runs w
  LEFT JOIN sessions s ON s.id=w.session_id
  JOIN task_owners o ON o.owner_id=coalesce(s.orchestrator_id,w.orchestrator_id)
  JOIN active_roots r ON r.id=o.task_id
  UNION ALL
  SELECT w.id AS task_id,w.id
  FROM workflow_runs w
  JOIN active_roots r ON r.id=w.id AND r.standalone=1
 )`

	// activityLatestCTE computes the maximum committed session_activity timestamp per root.
	activityLatestCTE = `activity_latest AS (
  SELECT a.task_id,max(coalesce(x.created_at_ms,a.created_at_ms)) AS latest_ms
  FROM session_activity a
  JOIN active_roots r ON r.id=a.task_id
  LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
  GROUP BY a.task_id
 )`

	// sessionLatestPrefix and sessionLatestSuffix wrap the fleet or scoped owner relation.
	sessionLatestPrefix = `session_latest AS (
  SELECT o.task_id,max(s.updated_at_ms) AS updated_ms
  FROM `
	sessionLatestSuffix = ` o
  JOIN active_roots r ON r.id=o.task_id
  JOIN sessions s ON s.orchestrator_id=o.owner_id
  GROUP BY o.task_id
 )`

	// runAndQueuedLatestCTEs compute workflow-run and accepted queued-message maxima per root.
	runAndQueuedLatestCTEs = `run_latest AS (
  SELECT tr.task_id,max(w.updated_at_ms) AS updated_ms
  FROM task_runs tr
  JOIN workflow_runs w ON w.id=tr.id
  GROUP BY tr.task_id
 ),
 queued_latest AS (
  SELECT m.owner AS task_id,max(m.accepted_at_ms) AS accepted_ms
  FROM managed_messages m
  JOIN active_roots r ON r.id=m.owner
  WHERE m.accepted_at_ms IS NOT NULL
  GROUP BY m.owner
 )`

	// effectiveActivityExpr combines root creation, activity events, sessions, runs, queued input, and restore time.
	effectiveActivityExpr = `max(
  r.initialized_at_ms,
  coalesce(a.latest_ms,r.initialized_at_ms),
  coalesce(m.updated_ms,r.initialized_at_ms),
  coalesce(p.updated_ms,r.initialized_at_ms),
  coalesce(q.accepted_ms,r.initialized_at_ms),
  coalesce(r.restored_at_ms,r.initialized_at_ms)
 )`

	// eligibleRootsFromWhere joins activity sources and applies the strict cutoff predicate to active roots.
	eligibleRootsFromWhere = `
 FROM active_roots r
 LEFT JOIN activity_latest a ON a.task_id=r.id
 LEFT JOIN session_latest m ON m.task_id=r.id
 LEFT JOIN run_latest p ON p.task_id=r.id
 LEFT JOIN queued_latest q ON q.task_id=r.id
 WHERE ` + effectiveActivityExpr + ` < ?`

	// fleetInactiveRootsQuery prefilters active visible root IDs whose effective activity strictly precedes cutoffMS.
	fleetInactiveRootsQuery = `WITH ` + taskroot.VisibleRootsCTE + `, ` + activeRootsCTE + `, ` +
		fleetRunKeysCTE + `, ` + activityLatestCTE + `, ` +
		sessionLatestPrefix + `task_owners` + sessionLatestSuffix + `, ` +
		runAndQueuedLatestCTEs + ` SELECT r.id` + eligibleRootsFromWhere + `
 ORDER BY r.id`

	// scopedAutoArchiveCandidateQuery rechecks one bound root's eligibility inside the writer transaction.
	scopedAutoArchiveCandidateQuery = `WITH RECURSIVE ` + taskroot.RootSeedCTE + `, ` +
		taskroot.ScopedOwnersCTE + `, ` + taskroot.ScopedVisibleRootsCTE + `, ` +
		activeRootsCTE + `, ` + taskroot.ScopedRunKeysCTE + `, ` + activityLatestCTE + `, ` +
		sessionLatestPrefix + `task_members` + sessionLatestSuffix + `, ` +
		runAndQueuedLatestCTEs + ` SELECT r.id,r.configuration IS NOT NULL,r.standalone` + eligibleRootsFromWhere
)

// InactiveRootIDs lists active visible root IDs whose effective activity strictly precedes cutoffMS.
func (s *Service) InactiveRootIDs(ctx context.Context, cutoffMS int64) (_ []string, err error) {
	rows, err := s.db.Reader.QueryContext(ctx, fleetInactiveRootsQuery, cutoffMS)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var ids []string
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, scanErr
		}
		ids = append(ids, id)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return ids, nil
}

// AdmitAutoArchive rechecks eligibility and guards one idle inactive root without interrupting active work.
func (s *Service) AdmitAutoArchive(ctx context.Context, id string, cutoffMS int64) (uc.Admission, error) {
	var admitted uc.Admission
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		candidate, found, err := lookupAutoArchiveCandidate(ctx, tx, id, cutoffMS)
		if err != nil || !found {
			return err
		}
		admitted, err = s.admitRoots(ctx, tx, []root{candidate}, selectActive, false)
		return err
	})
	if isCleanAutoArchiveSkip(txErr) {
		return uc.Admission{}, nil
	}
	if txErr != nil {
		return uc.Admission{}, txErr
	}
	return admitted, nil
}

// isCleanAutoArchiveSkip reports expected active-work or fence rejections without masking rollback failures.
func isCleanAutoArchiveSkip(err error) bool {
	if err == nil {
		return false
	}
	if _, joined := errors.AsType[interface {
		error
		Unwrap() []error
	}](err); joined {
		return false
	}
	if errors.Is(err, branch.ErrFenced) {
		return true
	}
	_, active := errors.AsType[uc.ActiveWorkError](err)
	return active
}

// lookupAutoArchiveCandidate reads one eligible inactive root inside the writer transaction.
func lookupAutoArchiveCandidate(ctx context.Context, tx *sql.Tx, id string, cutoffMS int64) (root, bool, error) {
	candidate := root{
		id:         "",
		project:    uc.Project{},
		managed:    false,
		archived:   false,
		standalone: false,
	}
	err := tx.QueryRowContext(ctx, scopedAutoArchiveCandidateQuery, id, cutoffMS).Scan(
		&candidate.id,
		&candidate.managed,
		&candidate.standalone,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return root{}, false, nil
	}
	if err != nil {
		return root{}, false, err
	}
	return candidate, true, nil
}
