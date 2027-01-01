// Package checkout verifies recorded workspace directories without changing the registry.
package checkout

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=checkout -build_constraint=!integration

// Repository reads checkout registrations and launch exclusions.
type Repository interface {
	// GetProject reads a project by its registered key.
	GetProject(ctx context.Context, key string) (workspace.Project, error)
	// GetWorktree reads a registered linked checkout by ID.
	GetWorktree(ctx context.Context, id string) (workspace.Worktree, error)
	// ListProjectWorktrees supplies candidates for matching a checkout without a durable ID.
	ListProjectWorktrees(ctx context.Context, key string) ([]workspace.Worktree, error)
	// RegisteredTaskCheckout reads the visible task's own recorded directory and worktree binding.
	RegisteredTaskCheckout(ctx context.Context, taskID string) (TaskCheckout, error)
	// CheckoutGuarded reports whether the writer excludes launches in this directory.
	CheckoutGuarded(ctx context.Context, cwd string) (bool, error)
}

// TaskCheckout identifies a visible task's recorded checkout without an observed-origin fallback.
type TaskCheckout struct {
	// PhysicalCWD is the canonical working directory recorded at launch.
	PhysicalCWD string
	// WorktreeID identifies the bound worktree, when still registered.
	WorktreeID mo.Option[string]
	// ProjectKey identifies the bound worktree's project.
	ProjectKey string
	// Removed records durable worktree removal, independent of path reuse.
	Removed bool
}

// DirResolver resolves live directories under host path policy.
type DirResolver interface {
	// ResolveWorkingDirectory returns the canonical physical directory after policy checks.
	ResolveWorkingDirectory(path string) (string, error)
}

// GitInspector observes live Git identity.
type GitInspector interface {
	// ListLinkedWorktrees returns the complete Git inventory including main.
	ListLinkedWorktrees(context.Context, string) ([]workspace.LinkedWorktreeEntry, error)
	// InspectCheckout returns the current checkout facts at a canonical directory.
	InspectCheckout(ctx context.Context, cwd string) (workspace.CheckoutInfo, error)
}

// ReviewOrigin records the launch facts of a task or one of its members.
type ReviewOrigin struct {
	GitCommonDir    mo.Option[string] // Recorded repository identity.
	SessionID       mo.Option[string] // Absent for the task itself.
	PhysicalCWD     string            // Physical launch directory.
	InitialGitError mo.Option[string] // Initial Git discovery diagnostic.
}

// ReviewOrigins reads visible tasks and their complete delegation trees.
type ReviewOrigins interface {
	// ReviewDirectories returns the task first, then its members.
	ReviewDirectories(context.Context, string) ([]ReviewOrigin, error)
}

// RootReader discovers live Git roots under host path policy.
type RootReader interface {
	// Worktree returns the physical Git top level containing cwd.
	Worktree(ctx context.Context, cwd string) (string, error)
}
