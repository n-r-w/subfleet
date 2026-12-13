package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// Bearer prefixes distinguish session proofs from owner credentials in tool observations.
const (
	ownerPrefix   = "sfo_"
	sessionPrefix = "sfs_"
	bearerBytes   = 32
)

// newBearer allocates independent credentials from cryptographic randomness.
func newBearer(prefix string) string {
	var bytes [bearerBytes]byte
	rand.Read(bytes[:])
	return prefix + hex.EncodeToString(bytes[:])
}

// AdmitRegistration permits negotiation for current registrations and accepted delegated sessions.
func (s *Service) AdmitRegistration(ctx context.Context, reg state.Registration) (bool, error) {
	if admitted := s.catalog.Admits(reg); admitted || !reg.Delegated {
		return admitted, nil
	}
	// Reconnecting lets the caller present a proof, not borrow grants from another mode.
	return s.repo.HasAcceptedSession(ctx, reg.Name)
}

// Identify checks a proof before using the persisted executor and depth.
func (s *Service) Identify(ctx context.Context, access state.Access) (state.Identity, error) {
	reg := access.Registration
	token, provided := access.SessionToken.Get()
	if !reg.Delegated {
		if provided {
			return state.Identity{}, mcp.UnexpectedSessionToken.WithDiagnostic(
				"main registration supplied delegated proof",
			)
		}
		return state.Identity{
			Agent:     reg.Name,
			Origin:    state.Origin{},
			SessionID: mo.None[string](),
			Depth:     0,
		}, nil
	}
	const invalid = "missing or invalid session proof"
	if token == "" {
		return state.Identity{}, mcp.InvalidSessionToken.WithDiagnostic(invalid)
	}
	identity, accepted, err := s.repo.ReadIdentity(ctx, token)
	if err != nil {
		return state.Identity{}, fmt.Errorf("read delegated identity: %w", err)
	}
	if !reg.Allows(identity) {
		return state.Identity{}, mcp.InvalidSessionToken.WithDiagnostic(invalid)
	}
	if !accepted {
		// A failed acceptance write leaves the reservation unchanged until recovery.
		s.mu.Lock()
		fault, failed := s.faults[identity.SessionID.OrEmpty()]
		s.mu.Unlock()
		if failed {
			return state.Identity{}, mcp.InvalidSessionToken.WithCause(fault.Failure.OrEmpty())
		}
		return state.Identity{}, mcp.PendingSessionToken.WithDiagnostic("first input not accepted yet")
	}
	return identity, nil
}

// VerifyOrchestrator returns the acting identity only when it owns the supplied credential.
func (s *Service) VerifyOrchestrator(ctx context.Context, credentials mcp.Credentials) (state.Identity, error) {
	_, actor, err := s.owner(ctx, credentials)
	return actor, err
}

// owner resolves a verifier within the exact main or session binding.
func (s *Service) owner(ctx context.Context, credentials mcp.Credentials) (string, state.Identity, error) {
	const invalid = "invalid orchestrator token"
	actor, err := s.Identify(ctx, credentials.Access)
	if err != nil {
		return "", state.Identity{}, err
	}
	if credentials.Token == "" {
		return "", state.Identity{}, mcp.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	id, err := s.repo.OrchestratorID(ctx, tokenVerifier(credentials.Token), actor)
	if err != nil {
		return "", state.Identity{}, fmt.Errorf("verify orchestrator: %w", err)
	}
	if id == "" {
		return "", state.Identity{}, mcp.InvalidOrchestratorToken.WithDiagnostic(invalid)
	}
	return id, actor, nil
}

// tokenVerifier derives the hash stored instead of the bearer token.
func tokenVerifier(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
