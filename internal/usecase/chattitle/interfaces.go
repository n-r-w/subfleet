// Package chattitle orchestrates opt-in background chat title generation and failure diagnostics.
package chattitle

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=chattitle -build_constraint=!integration

// PromptRecord holds the persisted first user prompt and resolved project metadata for title generation.
type PromptRecord struct {
	TaskID      string            // Managed chat orchestrator ID.
	TitleSource string            // Current durable title provenance of the managed chat.
	Body        string            // Raw text body of message position 0 for the committed attempt.
	ImageCount  int               // Number of image attachments recorded in the message manifest.
	ProjectKey  mo.Option[string] // Canonical key of a registered project when present, otherwise None.
	ProjectName string            // Visible project label to exclude from generated titles, or empty.
}

// Repository loads committed first prompts and atomically applies generated titles.
type Repository interface {
	// LoadFirstPrompt reads the committed prompt metadata for attemptID, returning false when absent.
	LoadFirstPrompt(ctx context.Context, taskID string, attemptID int64) (PromptRecord, bool, error)
	// ApplyGeneratedTitle updates title only while title_source is still fallback, reporting whether a row changed.
	ApplyGeneratedTitle(ctx context.Context, taskID, title string) (bool, error)
}

// SettingsReader resolves effective shared preferences for a namespace and optional project scope.
type SettingsReader interface {
	// Resolve returns effective preferences at global scope or with project overrides applied.
	Resolve(
		ctx context.Context,
		namespace settings.Namespace,
		projectKey mo.Option[string],
	) (settings.ResolvedNamespace, error)
}

// TextRunner lists eligible text-generation backends and runs isolated one-shot generation.
type TextRunner interface {
	// Backends lists eligible configured text-generation backends with live availability status.
	Backends(ctx context.Context) []domaintextgen.Backend
	// Generate invokes the selected or automatic eligible backend with one bounded prompt.
	Generate(ctx context.Context, prompt domaintextgen.Prompt) (domaintextgen.Completion, error)
}

// LiveNotifier broadcasts task updates to connected Web Workbench streams.
type LiveNotifier interface {
	// NotifyTasksChanged wakes fleet and watched-task subscribers for the given task IDs.
	NotifyTasksChanged(taskIDs []string)
}
