package settings

import (
	"context"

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
	// ResetAll removes every known field, preserving unrecognized keys.
	ResetAll bool
	// KnownKeys identifies the currently registered fields for ResetAll.
	KnownKeys []string
	// UpdatedAtMs is the write time in Unix milliseconds.
	UpdatedAtMs int64
}

// NamespaceRegistration pairs a typed schema with optional feature validation.
type NamespaceRegistration struct {
	// Spec describes the namespace's fields.
	Spec settings.NamespaceSpec
	// Validate optionally rejects candidate preferences before a patch is written.
	Validate func(
		ctx context.Context, scope settings.Scope, effective, explicit map[string]settings.Value,
	) []settings.FieldError
}
