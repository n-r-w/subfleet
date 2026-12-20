package registration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

const (
	// allocateOrchestrator advances the persisted owner sequence and returns the new value.
	allocateOrchestrator = `INSERT INTO sequences (name, last_value) VALUES ('orchestrator', 1)
		ON CONFLICT(name) DO UPDATE SET last_value = last_value + 1 RETURNING last_value`

	// insertOrchestrator stores a new owner with its credential verifier and optional workspace origin.
	insertOrchestrator = `INSERT INTO orchestrators
 (id, token_hash, initialized_at_ms, parent_session_id, cwd, physical_cwd, git_common_dir)
 VALUES (?, ?, ?, ?, ?, ?, ?)`

	// verifyOrchestrator checks the indexed verifier without exposing it.
	verifyOrchestrator = `SELECT o.id,coalesce(root.id,''),root.archived_at_ms IS NOT NULL
 FROM orchestrators o LEFT JOIN task_owners own ON own.owner_id=o.id
 LEFT JOIN orchestrators root ON root.id=own.task_id AND root.managed_epoch IS NULL
 WHERE o.token_hash = ? AND o.parent_session_id IS ? AND o.managed_epoch IS NULL`

	// AcceptedSession identifies a durable first acceptance independent of current status.
	AcceptedSession = `turn_started_at_ms IS NOT NULL`

	// orchestratorID formats the public owner identifier.
	orchestratorID = "orch-%d"
)

// allocateOwner reserves the next global orchestrator identifier inside tx.
func allocateOwner(ctx context.Context, tx *sql.Tx) (string, error) {
	var seq int64
	if err := tx.QueryRowContext(ctx, allocateOrchestrator).Scan(&seq); err != nil {
		return "", fmt.Errorf("allocate orchestrator ID: %w", err)
	}
	return fmt.Sprintf(orchestratorID, seq), nil
}

// CreateOrchestrator allocates an owner and commits its verifier in the same transaction.
func (s *Service) CreateOrchestrator(ctx context.Context, data orchestrator.NewOrchestrator) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		id, err := allocateOwner(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(
			ctx,
			insertOrchestrator,
			id,
			data.TokenHash,
			data.InitializedAt.UnixMilli(),
			data.ParentSessionID.ToPointer(),
			data.CWD.ToPointer(),
			data.PhysicalCWD.ToPointer(),
			data.GitCommonDir.ToPointer(),
		); err != nil {
			return fmt.Errorf("insert orchestrator %s: %w", id, err)
		}
		return nil
	})
}

// VerifyRegistration authenticates an external credential and restores its archived external root if needed.
func (s *Service) VerifyRegistration(
	ctx context.Context, tokenHash string, parentSessionID mo.Option[string],
) (orchestrator.Registration, error) {
	args := []any{tokenHash, parentSessionID.ToPointer()}
	registration, rootID, archived, err := readRegistration(
		s.db.Reader.QueryRowContext(ctx, verifyOrchestrator, args...),
	)
	if err != nil || !archived {
		return registration, err
	}
	err = s.db.Transact(ctx, func(tx *sql.Tx) error {
		// A concurrent restore, deletion or credential change can win before the write.
		registration, rootID, archived, err = readRegistration(tx.QueryRowContext(ctx, verifyOrchestrator, args...))
		if err != nil || !archived {
			return err
		}
		if guardErr := taskroot.CheckGuard(ctx, tx, rootID); guardErr != nil {
			return guardErr
		}
		changed, writeErr := taskroot.SetArchived(ctx, tx, rootID, false, mo.None[int64]())
		if writeErr != nil {
			return writeErr
		}
		registration.RestoredRoot = mo.TupleToOption(rootID, changed)
		return nil
	})
	if err != nil {
		return orchestrator.Registration{}, fmt.Errorf("restore active external task: %w", err)
	}
	return registration, nil
}

// readRegistration decodes the credential and its exact root without distinguishing missing verifiers.
func readRegistration(row *sql.Row) (registration orchestrator.Registration, rootID string, archived bool, err error) {
	err = row.Scan(&registration.Owner, &rootID, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return orchestrator.Registration{}, "", false, nil
	}
	if err != nil {
		return orchestrator.Registration{}, "", false, fmt.Errorf("lookup orchestrator verifier: %w", err)
	}
	return registration, rootID, archived, nil
}

// ReadIdentity returns an accepted or still-starting session and its first acceptance evidence.
func (s *Service) ReadIdentity(
	ctx context.Context, id string,
) (actor delegation.Identity, accepted bool, version execution.Version, err error) {
	const lookup = `SELECT agent,initiator,cwd,physical_cwd,git_common_dir,
 json_extract(launch_settings_json,'$.depth'),` + AcceptedSession + `,execution_revision,attempt_id
 FROM sessions WHERE id=? AND (status=? OR ` + AcceptedSession + `)`
	err = s.db.Reader.QueryRowContext(ctx, lookup, id, execution.Starting).Scan(&actor.Agent,
		&actor.Origin.Initiator, &actor.Origin.CWD, &actor.Origin.PhysicalCWD, &actor.Origin.GitCommonDir,
		&actor.Depth, &accepted, &version.Revision, &version.AttemptID)
	if errors.Is(err, sql.ErrNoRows) {
		return delegation.Identity{}, false, execution.Version{}, nil
	}
	if err != nil {
		return delegation.Identity{}, false, execution.Version{}, fmt.Errorf("lookup session identity: %w", err)
	}
	actor.SessionID = mo.Some(id)
	return actor, accepted, version, nil
}
