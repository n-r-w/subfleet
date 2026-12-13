package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

const (
	// allocateOrchestrator advances the persisted owner sequence and returns the new value.
	allocateOrchestrator = `INSERT INTO sequences (name, last_value) VALUES ('orchestrator', 1)
		ON CONFLICT(name) DO UPDATE SET last_value = last_value + 1 RETURNING last_value`

	// insertOrchestrator stores a new owner with its credential verifier.
	insertOrchestrator = `INSERT INTO orchestrators (id, token_hash, initialized_at_ms, agent, parent_session_id)
 VALUES (?, ?, ?, ?, ?)`

	// verifyOrchestrator checks the indexed verifier without exposing it.
	verifyOrchestrator = `SELECT id FROM orchestrators WHERE token_hash = ? AND agent=? AND parent_session_id IS ?`

	// acceptedSession identifies a durable first acceptance for registration and proof checks.
	acceptedSession = `turn_started_at_ms IS NOT NULL`

	// orchestratorID formats the public owner identifier.
	orchestratorID = "orch-%d"
)

// CreateOrchestrator allocates an owner and commits its verifier in the same transaction.
func (s *Service) CreateOrchestrator(ctx context.Context, data session.NewOrchestrator) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, allocateOrchestrator).Scan(&seq); err != nil {
			return fmt.Errorf("allocate orchestrator ID: %w", err)
		}
		id := fmt.Sprintf(orchestratorID, seq)
		if _, err := tx.ExecContext(
			ctx,
			insertOrchestrator,
			id,
			data.TokenHash,
			data.InitializedAt.UnixMilli(),
			data.Actor.Agent,
			data.Actor.SessionID.ToPointer(),
		); err != nil {
			return fmt.Errorf("insert orchestrator %s: %w", id, err)
		}
		return nil
	})
}

// OrchestratorID resolves a verifier to its committed owner, or empty if absent.
func (s *Service) OrchestratorID(ctx context.Context, tokenHash string, actor state.Identity) (string, error) {
	var id string
	err := s.db.Reader.QueryRowContext(ctx, verifyOrchestrator, tokenHash, actor.Agent, actor.SessionID.ToPointer()).
		Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("lookup orchestrator verifier: %w", err)
	}
	return id, nil
}

// HasAcceptedSession reports whether the named executor has accepted delegated work.
func (s *Service) HasAcceptedSession(ctx context.Context, agent string) (bool, error) {
	const lookup = `SELECT EXISTS(SELECT 1 FROM sessions WHERE agent=? AND ` + acceptedSession + `)`
	var found bool
	if err := s.db.Reader.QueryRowContext(ctx, lookup, agent).Scan(&found); err != nil {
		return false, fmt.Errorf("check accepted sessions for agent %q: %w", agent, err)
	}
	return found, nil
}

// ReadIdentity returns the session bound to the bearer and whether its first acceptance committed.
func (s *Service) ReadIdentity(ctx context.Context, proof string) (state.Identity, bool, error) {
	const lookup = `SELECT id,agent,initiator,cwd,physical_cwd,git_common_dir,
 json_extract(launch_settings_json,'$.depth'),` + acceptedSession + `
 FROM sessions WHERE session_token=?`
	var actor state.Identity
	var id string
	var accepted bool
	err := s.db.Reader.QueryRowContext(ctx, lookup, proof).Scan(&id, &actor.Agent,
		&actor.Origin.Initiator, &actor.Origin.CWD, &actor.Origin.PhysicalCWD, &actor.Origin.GitCommonDir,
		&actor.Depth, &accepted)
	if errors.Is(err, sql.ErrNoRows) {
		return state.Identity{}, false, nil
	}
	if err != nil {
		return state.Identity{}, false, fmt.Errorf("lookup session identity: %w", err)
	}
	actor.SessionID = mo.Some(id)
	return actor, accepted, nil
}
