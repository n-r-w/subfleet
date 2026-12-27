package orchestrator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// ownerPrefix identifies issued orchestrator tokens.
const ownerPrefix = "sfo_"

// bearerBytes provides 64 bits of randomness for each orchestrator token.
const bearerBytes = 8

// newBearer allocates independent credentials from cryptographic randomness.
func newBearer() string {
	var bytes [bearerBytes]byte
	rand.Read(bytes[:])
	return ownerPrefix + hex.EncodeToString(bytes[:])
}

// Identify resolves the bridge binding against durable session facts before each privileged call.
func (s *Service) Identify(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error) {
	return s.identify(ctx, sessionID, true)
}

// IdentifyForDiscovery resolves the caller identity for capability discovery, including starting delegated sessions.
func (s *Service) IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error) {
	return s.identify(ctx, sessionID, false)
}

// identify resolves the bridge binding and optionally requires first-turn acceptance.
func (s *Service) identify(
	ctx context.Context,
	sessionID mo.Option[string],
	requireAccepted bool,
) (delegation.Identity, error) {
	id, delegated := sessionID.Get()
	if !delegated {
		return delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		}, nil
	}
	identity, accepted, version, err := s.repo.ReadIdentity(ctx, id)
	if err != nil {
		return delegation.Identity{}, fmt.Errorf("read delegated identity: %w", err)
	}
	if identity.SessionID.IsNone() {
		return delegation.Identity{}, delegation.InvalidSession.WithDiagnostic(
			"unknown or unaccepted delegated session",
		)
	}
	if !accepted {
		// A failed acceptance write leaves the reservation unchanged until recovery.
		fault, failed := s.faults.WriteFault(id)
		if failed && fault.Version == version {
			return delegation.Identity{}, delegation.InvalidSession.WithCause(fault.Failure.OrEmpty())
		}
		if requireAccepted {
			return delegation.Identity{}, delegation.PendingSession.WithDiagnostic("first input not accepted yet")
		}
	}
	return identity, nil
}

// VerifyOrchestrator returns the acting identity only when it owns the supplied credential.
func (s *Service) VerifyOrchestrator(
	ctx context.Context, credentials delegation.Credentials,
) (delegation.Identity, error) {
	id, actor, err := s.owner(ctx, credentials)
	if err != nil {
		return delegation.Identity{}, err
	}
	actor.OrchestratorID = mo.Some(id)
	return actor, nil
}

// owner resolves a verifier within the exact external or delegated binding.
func (s *Service) owner(ctx context.Context, credentials delegation.Credentials) (string, delegation.Identity, error) {
	const invalid = "invalid orchestrator token"
	actor, err := s.Identify(ctx, credentials.SessionID)
	if err != nil {
		return "", delegation.Identity{}, err
	}
	if credentials.Token == "" {
		return "", delegation.Identity{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	registered, err := s.repo.VerifyRegistration(ctx, tokenVerifier(credentials.Token), actor.SessionID)
	if err != nil {
		return "", delegation.Identity{}, fmt.Errorf("verify orchestrator: %w", err)
	}
	if registered.Owner == "" {
		return "", delegation.Identity{}, delegation.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	if id, restored := registered.RestoredRoot.Get(); restored && s.faults != nil {
		s.faults.NotifyTasksChanged([]string{id})
	}
	return registered.Owner, actor, nil
}

// tokenVerifier derives the hash stored instead of the bearer token.
func tokenVerifier(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
