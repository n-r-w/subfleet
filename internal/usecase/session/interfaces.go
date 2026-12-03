package session

import (
	"context"
	"time"
)

// SessionRepository commits creation of an orchestrator and its credential verifier.
//
//nolint:revive // SessionRepository is the architecture's named storage port.
type SessionRepository interface {
	CreateOrchestrator(ctx context.Context, data NewOrchestrator) error
	HasOrchestrator(ctx context.Context, tokenHash string) (bool, error)
}

// NewOrchestrator contains only the data that may be persisted for an initialization.
type NewOrchestrator struct {
	TokenHash     string
	InitializedAt time.Time
}
