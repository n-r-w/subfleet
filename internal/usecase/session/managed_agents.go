package session

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
)

// acquireSelection serializes selection and pruning without tying up the actor registry.
func (s *Service) acquireSelection(ctx context.Context) error {
	select {
	case s.selection <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// agentReference captures the opaque binding from the launch reserved for this session.
func (p PreparedLaunch) agentReference() driver.AgentReference {
	return driver.AgentReference{
		Driver:     p.Driver,
		Definition: p.ManagedAgent,
		Launch:     string(p.Snapshot),
	}
}

// releaseSelection forgets an in-flight reference after its reservation is durable or rejected.
func (s *Service) releaseSelection(ref driver.AgentReference) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlight[ref] == 1 {
		delete(s.inFlight, ref)
	} else {
		s.inFlight[ref]--
	}
}

// SweepManagedAgents protects one driver's selected and saved bindings during pruning.
func (s *Service) SweepManagedAgents(
	ctx context.Context,
	kind driver.Kind,
	prune func(context.Context, []driver.AgentReference) error,
) error {
	if err := s.acquireSelection(ctx); err != nil {
		return err
	}
	defer func() { <-s.selection }()
	// Capture selections first: a reference leaves inFlight only after its database write returns.
	s.mu.Lock()
	var retained []driver.AgentReference
	for ref := range s.inFlight {
		if ref.Driver == kind {
			retained = append(retained, ref)
		}
	}
	s.mu.Unlock()
	durable, err := s.repo.ReadSavedAgentReferences(ctx, kind)
	if err != nil {
		return fmt.Errorf("read saved agent references for %q: %w", kind, err)
	}
	return prune(ctx, append(retained, durable...))
}
