// Package catalog applies agent grants and checks backend availability.
package catalog

import (
	"crypto/rand"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/samber/mo"

	workbench "github.com/n-r-w/subfleet/internal/usecase/workbench"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// publication pairs an immutable configuration snapshot with a unique revision token.
type publication struct {
	// cfg is the validated immutable configuration snapshot.
	cfg *config.Config
	// revision uniquely identifies this publication for stale-selection checks.
	revision string
}

// Service owns the active validated snapshot and checks availability by driver.
type Service struct {
	// active holds the currently published immutable configuration snapshot.
	active   atomic.Pointer[publication]
	checkers map[driver.Kind]AvailabilityChecker
}

// Service supplies the host and Operator views of the catalog.
var (
	_ executionuc.ManagedCatalog    = (*Service)(nil)
	_ workbench.Catalog             = (*Service)(nil)
	_ workflow.Catalog              = (*Service)(nil)
	_ workspace.CatalogConfig       = (*Service)(nil)
	_ mcpuc.Catalog                 = (*Service)(nil)
	_ httpcontroller.CatalogUsecase = (*Service)(nil)
	_ executionuc.CatalogPolicy     = (*Service)(nil)
	_ daemon.CatalogLifecycle       = (*Service)(nil)
	_ hook.Catalog                  = (*Service)(nil)
	_ textgenuc.CatalogReader       = (*Service)(nil)
)

// New takes ownership of the validated configuration snapshot.
func New(cfg config.Config, checkers map[driver.Kind]AvailabilityChecker) *Service {
	s := &Service{
		active:   atomic.Pointer[publication]{},
		checkers: checkers,
	}
	s.Publish(cfg)
	return s
}

// Publish replaces the complete immutable snapshot after candidate preparation succeeds.
func (s *Service) Publish(cfg config.Config) {
	s.active.Store(&publication{
		cfg:      &cfg,
		revision: rand.Text(),
	})
}

// Config returns the active snapshot. Callers must not mutate its maps or slices.
func (s *Service) Config() config.Config { return *s.active.Load().cfg }

// WorktreeBranchPrefix returns the active prefix for generated worktree branches.
func (s *Service) WorktreeBranchPrefix() string { return s.active.Load().cfg.WorktreeBranchPrefix }

// WorkflowCatalog selects a consistent generation for discovery, activation or continuation.
func (s *Service) WorkflowCatalog() config.WorkflowCatalog {
	return s.active.Load().cfg.Catalog()
}

// ToolAccess reads discovery grants and the role's wait ceiling from one active snapshot.
func (s *Service) ToolAccess(actor delegation.Identity) mcpuc.ToolAccess {
	cfg := s.active.Load().cfg
	subagents, workflows, initNeeded := toolAccessFrom(cfg, actor)
	return mcpuc.ToolAccess{
		Subagents:   subagents,
		Workflows:   workflows,
		Init:        initNeeded,
		WaitPolicy:  waitPolicyFrom(cfg, actor),
		MemoryScope: memoryAccessFrom(cfg, actor),
	}
}

// MemoryAccess resolves the caller's current memory grant.
func (s *Service) MemoryAccess(actor delegation.Identity) memory.Scope {
	return memoryAccessFrom(s.active.Load().cfg, actor)
}

// memoryAccessFrom evaluates memory policy within one published catalog.
func memoryAccessFrom(cfg *config.Config, actor delegation.Identity) memory.Scope {
	if !cfg.Memory.Enabled || actor.ManagedRootID.IsNone() || actor.RootProjectExcluded {
		return memory.ScopeNone
	}
	if actor.SessionID.IsNone() {
		return memory.ScopeAll
	}
	return cfg.Agents[actor.Agent].MemoryScope
}

// WaitPolicy resolves the delegated caller's ceiling from the active configuration.
func (s *Service) WaitPolicy(actor delegation.Identity) delegation.WaitPolicy {
	return waitPolicyFrom(s.active.Load().cfg, actor)
}

// waitPolicyFrom applies only a verified delegated role's configured ceiling.
func waitPolicyFrom(cfg *config.Config, actor delegation.Identity) delegation.WaitPolicy {
	if actor.SessionID.IsNone() {
		return delegation.WaitPolicy{}
	}
	seconds, configured := cfg.Agents[actor.Agent].MaxWaitSeconds.Get()
	return delegation.NewWaitPolicy(mo.TupleToOption(time.Duration(seconds)*time.Second, configured))
}

// toolAccessFrom evaluates subagent, workflow, and init discovery permissions for actor against one snapshot.
func toolAccessFrom(cfg *config.Config, actor delegation.Identity) (subagents, workflows, initNeeded bool) {
	catalog := cfg.Catalog()
	permissions, ok := catalog.PermissionsFor(actor.Agent)
	if !ok {
		return false, false, false
	}
	subagents = actor.Depth < cfg.MaxDepth && permissions.Agents.Any()
	workflows = catalog.Enabled() && permissions.Workflows.Any()
	initNeeded = subagents || (actor.SessionID.IsNone() && workflows)
	return subagents, workflows, initNeeded
}

// grants returns only the current permissions of the acting identity.
func grants(cfg *config.Config, actor delegation.Identity) (config.Grants, error) {
	permissions, ok := cfg.Catalog().PermissionsFor(actor.Agent)
	if !ok {
		return config.Grants{}, fmt.Errorf("agent %q is no longer configured", actor.Agent)
	}
	return permissions.Agents, nil
}
