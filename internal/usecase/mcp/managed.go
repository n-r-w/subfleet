package mcp

import (
	"context"

	"github.com/samber/mo"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// managedMarker is a non-secret placeholder for tools requiring an orchestrator token.
const managedMarker = "managed"

// VerifyBinding authenticates each transport request before SDK session lookup.
func (s *Service) VerifyBinding(ctx context.Context, proof string) (mcpcontroller.ManagedPrincipal, error) {
	verified, err := s.orchestrators.VerifyBinding(ctx, proof)
	return mcpcontroller.ManagedPrincipal(verified), err
}

// verifyOwner never consults a model-selected bearer on a managed connection.
func (s *Service) verifyOwner(ctx context.Context, creds mcpcontroller.Caller) (delegation.Identity, error) {
	if binding, ok := creds.Binding.Get(); ok {
		if creds.Credentials.Token != managedMarker || creds.Credentials.SessionID.IsSome() {
			return delegation.Identity{}, delegation.InvalidOrchestratorToken.WithDiagnostic(
				"invalid managed token marker",
			)
		}
		return managedActor(binding), nil
	}
	return s.orchestrators.VerifyOrchestrator(ctx, creds.Credentials)
}

// managedActor constructs the top-level orchestrator identity bound to a verified managed root.
func managedActor(binding delegation.ManagedBinding) delegation.Identity {
	return delegation.Identity{
		Agent:          config.Orchestrator,
		SessionID:      mo.None[string](),
		OrchestratorID: mo.Some(binding.Owner),
		Depth:          0,
		Origin:         delegation.Origin{},
	}
}
