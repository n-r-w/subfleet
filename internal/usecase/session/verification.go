package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
)

// VerifyOrchestrator checks a bearer token against the persisted verifier.
func (s *Service) VerifyOrchestrator(ctx context.Context, token string) error {
	_, err := s.owner(ctx, token)
	return err
}

// owner resolves a bearer verifier without passing the bearer beyond the use case.
func (s *Service) owner(ctx context.Context, token string) (string, error) {
	const invalidToken = "invalid orchestrator token"
	if token == "" {
		return "", mcp.InvalidOrchestratorToken.WithCause(errors.New(invalidToken))
	}
	id, err := s.repo.OrchestratorID(ctx, tokenVerifier(token))
	if err != nil {
		return "", fmt.Errorf("verify orchestrator: %w", err)
	}
	if id == "" {
		return "", mcp.InvalidOrchestratorToken.WithCause(errors.New(invalidToken))
	}
	return id, nil
}

// tokenVerifier derives the hash stored instead of the bearer token.
func tokenVerifier(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
