package registration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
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
	verifyOrchestrator = `WITH RECURSIVE matched(id) AS (
 SELECT o.id FROM orchestrators o
 WHERE o.token_hash = ? AND o.parent_session_id IS ? AND o.managed_epoch IS NULL
 ), owner_seed(id) AS (SELECT id FROM matched), ` + taskroot.OwnerLineageCTE + `
 SELECT matched.id,coalesce(root.id,''),root.archived_at_ms IS NOT NULL
 FROM matched LEFT JOIN lineage l ON l.parent IS NULL
 LEFT JOIN orchestrators root ON root.id=l.id AND root.managed_epoch IS NULL`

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
		changed, writeErr := taskroot.Restore(ctx, tx, rootID, false, time.Now().UnixMilli())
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

// ReadManagedRoot reads the canonical project and policy for a managed owner.
func (s *Service) ReadManagedRoot(ctx context.Context, ownerID string) (projectKey string, excluded bool, err error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	root, err := readRootProject(ctx, tx, ownerID)
	if err != nil {
		return "", false, err
	}
	if root.managedID.OrEmpty() != ownerID || ownerID == "" {
		return "", false, memory.ErrTargetNotFound
	}
	return root.projectKey, root.excluded, nil
}

// ReadIdentity returns an accepted or still-starting session and its first acceptance evidence.
func (s *Service) ReadIdentity(
	ctx context.Context, id string,
) (actor delegation.Identity, accepted bool, version execution.Version, err error) {
	const lookup = `SELECT agent,initiator,cwd,physical_cwd,git_common_dir,
 json_extract(launch_settings_json,'$.depth'),` + AcceptedSession + `,execution_revision,attempt_id,orchestrator_id
 FROM sessions WHERE id=? AND (status=? OR ` + AcceptedSession + `)`
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return delegation.Identity{}, false, execution.Version{}, err
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	var ownerID string
	err = tx.QueryRowContext(ctx, lookup, id, execution.Starting).Scan(&actor.Agent,
		&actor.Origin.Initiator, &actor.Origin.CWD, &actor.Origin.PhysicalCWD, &actor.Origin.GitCommonDir,
		&actor.Depth, &accepted, &version.Revision, &version.AttemptID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return delegation.Identity{}, false, execution.Version{}, nil
	}
	if err != nil {
		return delegation.Identity{}, false, execution.Version{}, fmt.Errorf("lookup session identity: %w", err)
	}
	root, err := readRootProject(ctx, tx, ownerID)
	if err != nil {
		return delegation.Identity{}, false, execution.Version{}, err
	}
	actor.SessionID = mo.Some(id)
	actor.ManagedRootID, actor.RootProjectKey, actor.RootProjectExcluded = root.managedID, root.projectKey, root.excluded
	return actor, accepted, version, nil
}

// rootProject carries the canonical navigation identity and policy in one pinned snapshot.
type rootProject struct {
	managedID  mo.Option[string] // Enclosing task ID when backed by a managed chat.
	projectKey string            // Derived from the durable navigation origin.
	excluded   bool              // Durable memory exclusion, defaulting to false without a registered project.
}

// readRootProject uses the shared task tree and navigation origin, not the child session's checkout.
func readRootProject(ctx context.Context, tx *sql.Tx, ownerID string) (rootProject, error) {
	const lineage = `WITH ` + taskroot.NavigationCTE + `
 SELECT mc.orchestrator_id,n.origin_git_common_dir,n.origin_physical_cwd
 FROM task_owners own JOIN navigation_roots n ON n.id=own.task_id
 LEFT JOIN managed_chats mc ON mc.orchestrator_id=n.id WHERE own.owner_id=?`
	var result rootProject
	var common, dir string
	err := tx.QueryRowContext(ctx, lineage, ownerID).Scan(&result.managedID, &common, &dir)
	if errors.Is(err, sql.ErrNoRows) {
		return rootProject{}, nil
	}
	if err != nil {
		return rootProject{}, fmt.Errorf("lookup task lineage: %w", err)
	}
	result.projectKey = projectid.Key(common, dir)
	const policy = `SELECT COALESCE((SELECT memory_excluded FROM projects WHERE key=?),0)`
	if policyErr := tx.QueryRowContext(ctx, policy, result.projectKey).Scan(&result.excluded); policyErr != nil {
		return rootProject{}, fmt.Errorf("lookup root project memory policy: %w", policyErr)
	}
	return result, nil
}
