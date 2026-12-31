package execution

import (
	"context"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// pendingStart owns one selected launch until reservation fails or storage takes over.
// Closing ready publishes its opaque reference, or None if preparation failed.
type pendingStart struct {
	id     string                           // Pre-launch reservation ID for cancellation lookup.
	done   chan struct{}                    // Closed after the reservation leaves inFlight.
	kind   driver.Kind                      // Driver kind whose managed agents this launch protects.
	cancel context.CancelFunc               // Cancels preparation on shutdown or branch stop.
	ready  chan struct{}                    // Closed once ref is finalized.
	ref    mo.Option[driver.AgentReference] // Prepared agent reference protected from pruning.
}

// agentReference captures the opaque binding from the launch reserved for this session.
func (p PreparedLaunch) agentReference() driver.AgentReference {
	return driver.AgentReference{
		Driver:     p.Driver,
		Definition: p.ManagedAgent,
		Launch:     string(p.Snapshot),
	}
}

// SweepManagedAgents protects one driver's selected and saved bindings during pruning.
func (s *Service) SweepManagedAgents(
	ctx context.Context,
	kind driver.Kind,
	prune func(context.Context, []driver.AgentReference) error,
) error {
	// Reload publishes before sweeping and serializes subsequent reloads. Newer
	// selections use that published catalog, already protected by the pruner.
	s.mu.Lock()
	var selected []*pendingStart
	for pending := range s.inFlight {
		if pending.kind == kind {
			selected = append(selected, pending)
		}
	}
	var createDone <-chan struct{}
	if s.managedCreateDone != nil && s.managedCreateKind == kind {
		createDone = s.managedCreateDone
	}
	s.mu.Unlock()

	var retained []driver.AgentReference
	for _, pending := range selected {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pending.ready:
			if ref, ok := pending.ref.Get(); ok {
				retained = append(retained, ref)
			}
		}
	}
	if createDone != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-createDone:
		}
	}

	// A selection absent from the snapshot has already failed or committed.
	durable, err := s.repo.ReadSavedAgentReferences(ctx, kind)
	if err != nil {
		return fmt.Errorf("read saved agent references for %q: %w", kind, err)
	}
	return prune(ctx, append(retained, durable...))
}
