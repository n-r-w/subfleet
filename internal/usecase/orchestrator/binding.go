package orchestrator

import (
	"context"
	"crypto/rand"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// IssueBinding does not authorize requests until Execution commits the verifier.
// Each handle has an independent one-shot discovery signal, including failed opens.
func (s *Service) IssueBinding() executionuc.ManagedProof {
	proof := rand.Text()
	verifier := tokenVerifier(proof)
	ready := make(chan struct{})
	s.mu.Lock()
	var tools []string
	s.listings[verifier] = func(names []string) { tools = names; close(ready) }
	s.mu.Unlock()
	return executionuc.ManagedProof{
		Proof:    proof,
		Verifier: verifier,
		Ready:    ready,
		ListedTools: func(ctx context.Context) ([]string, error) {
			select {
			case <-ready:
				return tools, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Retire: func() {
			s.mu.Lock()
			delete(s.listings, verifier)
			s.mu.Unlock()
		},
	}
}

// toolsListed signals once while live. A nil callback marks an already listed binding.
func (s *Service) toolsListed(verifier string, names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if publish := s.listings[verifier]; publish != nil {
		publish(names)
		s.listings[verifier] = nil
	}
}

// VerifyBinding requires both a live launch and the registration's current verifier.
func (s *Service) VerifyBinding(ctx context.Context, proof string) (mcp.VerifiedBinding, error) {
	const invalid = "invalid managed bridge binding"
	verifier := tokenVerifier(proof)
	s.mu.Lock()
	_, live := s.listings[verifier]
	s.mu.Unlock()
	if !live {
		return mcp.VerifiedBinding{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	owner, err := s.repo.LookupBinding(ctx, verifier)
	if err != nil {
		return mcp.VerifiedBinding{}, err
	}
	if owner.Binding.Owner == "" {
		return mcp.VerifiedBinding{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	return mcp.VerifiedBinding{
		Binding:     owner.Binding,
		HasSessions: owner.HasSessions,
		HasRuns:     owner.HasRuns,
		ToolsListed: func(names []string) { s.toolsListed(verifier, names) },
	}, nil
}
