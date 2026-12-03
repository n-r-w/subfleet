package session

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	// allocateOrchestrator advances the persisted owner sequence and returns the new value.
	allocateOrchestrator = `INSERT INTO sequences (name, last_value) VALUES ('orchestrator', 1)
		ON CONFLICT(name) DO UPDATE SET last_value = last_value + 1 RETURNING last_value`

	// insertOrchestrator stores a new owner with its credential verifier.
	insertOrchestrator = `INSERT INTO orchestrators (id, token_hash, initialized_at_ms) VALUES (?, ?, ?)`

	// verifyOrchestrator checks the indexed verifier without exposing it.
	verifyOrchestrator = `SELECT EXISTS (SELECT 1 FROM orchestrators WHERE token_hash = ?)`

	// orchestratorID formats the public owner identifier.
	orchestratorID = "orch-%d"
)

// CreateOrchestrator allocates an owner and commits its verifier in the same transaction.
func (s *Service) CreateOrchestrator(ctx context.Context, data session.NewOrchestrator) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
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
		); err != nil {
			return fmt.Errorf("insert orchestrator %s: %w", id, err)
		}
		return nil
	})
}

// HasOrchestrator checks whether the committed verifier belongs to an orchestrator.
func (s *Service) HasOrchestrator(ctx context.Context, tokenHash string) (bool, error) {
	var exists bool
	if err := s.writer.QueryRowContext(ctx, verifyOrchestrator, tokenHash).Scan(&exists); err != nil {
		return false, fmt.Errorf("lookup orchestrator verifier: %w", err)
	}
	return exists, nil
}
