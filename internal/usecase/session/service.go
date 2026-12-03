// Package session owns durable orchestrator initialization.
package session

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
)

// Service creates orchestrator credentials.
type Service struct {
	repo SessionRepository
}

// Service provides durable initialization to the MCP controller.
var _ mcp.DelegationUsecase = (*Service)(nil)

// New constructs the service that issues orchestrator credentials.
func New(repo SessionRepository) *Service {
	return &Service{repo: repo}
}

// Initialize issues a credential only after its verifier has been committed.
func (s *Service) Initialize(ctx context.Context) (mcp.Initialization, error) {
	token := rand.Text()
	if err := s.repo.CreateOrchestrator(ctx, NewOrchestrator{
		TokenHash: tokenVerifier(token), InitializedAt: time.Now(),
	}); err != nil {
		return mcp.Initialization{}, fmt.Errorf("initialize orchestrator: %w", err)
	}
	return mcp.Initialization{Token: token}, nil
}
