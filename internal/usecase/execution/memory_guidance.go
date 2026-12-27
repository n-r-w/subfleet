package execution

import (
	"context"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Caller-scoped memory guidance injected only when the session holds active memory access.
const (
	memoryGuidanceAll = "Subfleet `memory_*` tools recover context missing from files " +
		"(for example, why a decision was made or dropped, or exact earlier wording and tool output), " +
		"and help you catch up on recent work or find what to continue across this and other projects. " +
		"When you need such context or need to read an `mref_...` reference, " +
		"load if needed and use `memory_*` instead of guessing or asking to repeat it."
	memoryGuidanceWorkspace = "Subfleet `memory_*` tools recover project context missing from files " +
		"(for example, why a decision was made or dropped, or exact earlier wording and tool output) " +
		"and help you catch up on recent work. " +
		"When you need such context or need to read an `mref_...` reference, " +
		"load if needed and use `memory_*` instead of guessing."
	memoryGuidanceCurrent = "Subfleet `memory_*` tools recover context from earlier work in the current chat " +
		"that is missing from files and the task " +
		"(for example, why a decision was made or dropped, or exact wording, findings, and tool output). " +
		"When you need such context or need to read an `mref_...` reference, " +
		"load if needed and use `memory_*` instead of guessing."
)

// memoryGuidanceText returns caller-scoped memory guidance, or an empty string when memory is disabled.
func memoryGuidanceText(scope memory.Scope) string {
	switch scope {
	case memory.ScopeAll:
		return memoryGuidanceAll
	case memory.ScopeWorkspace:
		return memoryGuidanceWorkspace
	case memory.ScopeCurrent:
		return memoryGuidanceCurrent
	case memory.ScopeNone:
		return ""
	default:
		return ""
	}
}

// managedMemoryGuidance resolves the active memory guidance for a managed orchestrator chat.
func (s *Service) managedMemoryGuidance(ctx context.Context, ownerID string) (string, error) {
	if s.managed.services.Bindings == nil || s.managed.services.Catalog == nil {
		return "", nil
	}
	projectKey, excluded, err := s.managed.services.Bindings.ResolveManagedRoot(ctx, ownerID)
	if err != nil {
		return "", fmt.Errorf("resolve managed root memory policy: %w", err)
	}
	actor := delegation.Identity{
		ManagedRootID:       mo.Some(ownerID),
		RootProjectKey:      projectKey,
		RootProjectExcluded: excluded,
		Agent:               config.Orchestrator,
		Origin:              delegation.Origin{},
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.Some(ownerID),
		Depth:               0,
	}
	return memoryGuidanceText(s.managed.services.Catalog.MemoryAccess(actor)), nil
}

// delegatedMemoryGuidance resolves the active memory guidance for a delegated subagent session.
func (s *Service) delegatedMemoryGuidance(ctx context.Context, sessionID string) (string, error) {
	if s.managed.services.Bindings == nil || s.managed.services.Catalog == nil {
		return "", nil
	}
	actor, err := s.managed.services.Bindings.IdentifyForDiscovery(ctx, mo.Some(sessionID))
	if err != nil {
		return "", fmt.Errorf("resolve delegated memory policy: %w", err)
	}
	return memoryGuidanceText(s.managed.services.Catalog.MemoryAccess(actor)), nil
}
