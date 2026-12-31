package settings

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=settings -build_constraint=!integration

// Store reads and atomically mutates explicit preferences.
type Store interface {
	// ProjectExists reports whether the project is in the registry.
	ProjectExists(ctx context.Context, projectKey string) (bool, error)
	// Get reads the requested known fields at one scope.
	Get(
		ctx context.Context,
		scope settings.Scope,
		projectKey string,
		namespace settings.Namespace,
		kinds map[string]settings.ValueKind,
	) (map[string]settings.Value, error)
	// ApplyPatch merges a mutation and returns only after commit.
	ApplyPatch(ctx context.Context, mutation PatchMutation) error
}

// LiveNotifier invalidates workspace snapshots after a settings commit.
type LiveNotifier interface {
	// NotifyWorkspaceChanged wakes workspace stream subscribers.
	NotifyWorkspaceChanged()
}

// PatchMutation carries the validated storage changes for a namespace.
type PatchMutation struct {
	// Scope identifies which layer to write.
	Scope settings.Scope
	// ProjectKey is empty at global scope.
	ProjectKey string
	// Namespace identifies the preference group.
	Namespace settings.Namespace
	// Set holds explicit values to write.
	Set map[string]settings.Value
	// Reset identifies explicit fields to remove.
	Reset []string
	// UpdatedAtMs is the write time in Unix milliseconds.
	UpdatedAtMs int64
}

// NamespaceRegistration pairs a typed schema with optional feature validation and post-commit callbacks.
type NamespaceRegistration struct {
	// Spec describes the namespace's fields.
	Spec settings.NamespaceSpec
	// Validate optionally rejects candidate preferences before a patch is written.
	Validate func(
		ctx context.Context, scope settings.Scope, effective, explicit map[string]settings.Value,
	) []settings.FieldError
	// OnChanged receives the affected project after commit, or None for global mutations.
	OnChanged func(ctx context.Context, projectKey mo.Option[string])
}
