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
