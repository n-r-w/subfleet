package registration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

// CreateManaged reserves the root in the transaction that creates its conversation.
func CreateManaged(
	ctx context.Context,
	tx *sql.Tx,
	cwd, physical string,
	git mo.Option[string],
	now time.Time,
) (string, error) {
	const insert = `INSERT INTO orchestrators (id,managed_epoch,initialized_at_ms,cwd,physical_cwd,git_common_dir)
 VALUES (?,0,?,?,?,?)`
	owner, err := allocateOwner(ctx, tx)
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, insert, owner, now.UnixMilli(), cwd, physical, git.ToPointer()); err != nil {
		return "", fmt.Errorf("reserve managed owner: %w", err)
	}
	return owner, nil
}

// BindManaged rotates the verifier and allocates the durable epoch in the handle admission transaction.
func BindManaged(ctx context.Context, tx *sql.Tx, owner, verifier string) (delegation.ManagedBinding, error) {
	const bind = `UPDATE orchestrators SET managed_epoch=managed_epoch+1,token_hash=?
 WHERE id=? AND managed_epoch IS NOT NULL RETURNING managed_epoch`
	var epoch int64
	if err := tx.QueryRowContext(ctx, bind, verifier, owner).Scan(&epoch); err != nil {
		return delegation.ManagedBinding{}, fmt.Errorf("bind managed owner %s: %w", owner, err)
	}
	return delegation.ManagedBinding{
		Owner:             owner,
		Epoch:             epoch,
		AutomaticDelivery: false,
	}, nil
}

// RevokeManaged cannot invalidate a newer handle when an old cleanup finishes late.
func RevokeManaged(ctx context.Context, tx *sql.Tx, binding delegation.ManagedBinding) error {
	const revoke = `UPDATE orchestrators SET token_hash=NULL WHERE id=? AND managed_epoch=?`
	_, err := tx.ExecContext(ctx, revoke, binding.Owner, binding.Epoch)
	return err
}

// ResetManaged invalidates the previous daemon's handles before MCP starts serving.
func (s *Service) ResetManaged(ctx context.Context) error {
	const reset = `UPDATE orchestrators SET token_hash=NULL WHERE managed_epoch IS NOT NULL AND token_hash IS NOT NULL`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, reset)
		return err
	})
}

// LookupBinding reads the currently authorized handle and evidence of work it owns in one snapshot.
func (s *Service) LookupBinding(ctx context.Context, verifier string) (orchestrator.BoundOwner, error) {
	const lookup = `SELECT o.id,o.managed_epoch,
 EXISTS (SELECT 1 FROM sessions WHERE orchestrator_id=o.id),
 EXISTS (SELECT 1 FROM workflow_runs WHERE orchestrator_id=o.id)
 FROM orchestrators o WHERE token_hash=? AND managed_epoch IS NOT NULL`
	var result orchestrator.BoundOwner
	err := s.db.Reader.QueryRowContext(ctx, lookup, verifier).
		Scan(&result.Binding.Owner, &result.Binding.Epoch, &result.HasSessions, &result.HasRuns)
	if errors.Is(err, sql.ErrNoRows) {
		return orchestrator.BoundOwner{}, nil
	}
	if err != nil {
		return orchestrator.BoundOwner{}, fmt.Errorf("lookup managed binding: %w", err)
	}
	return result, nil
}
