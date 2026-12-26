package orchestrator

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// bridgeListing maps a live attempt key to its durable verifier and one-shot discovery callback.
type bridgeListing struct {
	// verifier is the durable hash stored for the managed handle.
	verifier string
	// publish records the discovered tool inventory once and is cleared afterward.
	publish func([]string)
	// maxWait holds the effective ceiling for this live attempt.
	maxWait mo.Option[time.Duration]
	// automaticDelivery is the capability of the live launch attempt.
	automaticDelivery bool
}

// attemptDiscovery holds the readiness signal and discovered tool names for one launch attempt.
type attemptDiscovery struct {
	// ready is closed when this attempt publishes its tool list.
	ready chan struct{}
	// tools stores the tool names reported by the attempt's tools/list call.
	tools []string
}

// IssueBinding does not authorize requests until Execution commits the verifier.
// Each handle has an independent readiness signal, while each open attempt gets its own inventory.
func (s *Service) IssueBinding() executionuc.ManagedProof {
	proof := rand.Text()
	verifier := tokenVerifier(proof)
	attempt := verifier
	ready := make(chan struct{})
	readyClosed := false
	current := &attemptDiscovery{
		ready: make(chan struct{}),
		tools: nil,
	}
	makeListing := func(state *attemptDiscovery, maxWait mo.Option[time.Duration], automatic bool) bridgeListing {
		return bridgeListing{
			verifier:          verifier,
			maxWait:           maxWait,
			automaticDelivery: automatic,
			publish: func(names []string) {
				state.tools = names
				close(state.ready)
				if !readyClosed {
					readyClosed = true
					close(ready)
				}
			},
		}
	}
	s.mu.Lock()
	s.listings[attempt] = makeListing(current, mo.None[time.Duration](), false)
	s.mu.Unlock()
	return executionuc.ManagedProof{
		Proof:    proof,
		Verifier: verifier,
		Ready:    ready,
		RetryProof: func() (string, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			// Serialize replacement with discovery and retirement. Keep the handle
			// secret intact for driver redaction; the nonce only correlates attempts.
			old, live := s.listings[attempt]
			if !live {
				return "", false
			}
			next := proof + "." + rand.Text()
			delete(s.listings, attempt)
			attempt = tokenVerifier(next)
			current = &attemptDiscovery{
				ready: make(chan struct{}),
				tools: nil,
			}
			s.listings[attempt] = makeListing(current, old.maxWait, old.automaticDelivery)
			return next, true
		},
		SetAutomaticDelivery: func(enabled bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if listing, live := s.listings[attempt]; live {
				listing.automaticDelivery = enabled
				s.listings[attempt] = listing
			}
		},
		SetWaitLimit: func(limit mo.Option[time.Duration]) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if listing, live := s.listings[attempt]; live {
				listing.maxWait = limit
				s.listings[attempt] = listing
			}
		},
		ListedTools: func(ctx context.Context) ([]string, error) {
			s.mu.Lock()
			state := current
			s.mu.Unlock()
			select {
			case <-state.ready:
				return state.tools, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Retire: func() {
			s.mu.Lock()
			delete(s.listings, attempt)
			s.mu.Unlock()
		},
	}
}

// toolsListed signals once while live. A nil callback marks an already listed binding.
func (s *Service) toolsListed(attempt string, names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if listing := s.listings[attempt]; listing.publish != nil {
		listing.publish(names)
		listing.publish = nil
		s.listings[attempt] = listing
	}
}

// VerifyBinding requires both a live launch and the registration's current verifier.
func (s *Service) VerifyBinding(ctx context.Context, proof string) (mcp.VerifiedBinding, error) {
	const invalid = "invalid managed bridge binding"
	attempt := tokenVerifier(proof)
	s.mu.Lock()
	listing, live := s.listings[attempt]
	s.mu.Unlock()
	if !live {
		return mcp.VerifiedBinding{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	owner, err := s.repo.LookupBinding(ctx, listing.verifier)
	if err != nil {
		return mcp.VerifiedBinding{}, err
	}
	if owner.Binding.Owner == "" {
		return mcp.VerifiedBinding{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	owner.Binding.AutomaticDelivery = listing.automaticDelivery
	return mcp.VerifiedBinding{
		Binding:     owner.Binding,
		HasSessions: owner.HasSessions,
		HasRuns:     owner.HasRuns,
		MaxWait:     listing.maxWait,
		ToolsListed: func(names []string) { s.toolsListed(attempt, names) },
	}, nil
}
