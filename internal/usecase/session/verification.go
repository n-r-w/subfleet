package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// VerifyOrchestrator checks a bearer token against the persisted verifier.
func (s *Service) VerifyOrchestrator(ctx context.Context, token string) error {
	const invalidToken = "invalid orchestrator token"
	if token == "" {
		return errors.New(invalidToken)
	}
	exists, err := s.repo.HasOrchestrator(ctx, tokenVerifier(token))
	if err != nil {
		return fmt.Errorf("verify orchestrator: %w", err)
	}
	if !exists {
		return errors.New(invalidToken)
	}
	return nil
}

// tokenVerifier derives the hash stored instead of the bearer token.
func tokenVerifier(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
