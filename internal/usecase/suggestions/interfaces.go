// Package suggestions manages on-demand next-prompt generation for managed chats.
package suggestions

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=suggestions -build_constraint=!integration

// HistorySource supplies filtered durable context only for managed chats.
type HistorySource interface {
	// SuggestionHistory reads the latest attempt and settled snapshots after the supplied settlement cursor.
	SuggestionHistory(ctx context.Context, chatID string, after int64) (History, error)
}

// SettingsReader resolves effective global and project preferences.
type SettingsReader interface {
	// Resolve applies project overrides to the given namespace.
	Resolve(
		ctx context.Context,
		namespace settings.Namespace,
		projectKey mo.Option[string],
	) (settings.ResolvedNamespace, error)
}

// OpenRequest fixes generation preferences for the life of an epoch.
type OpenRequest struct {
	Backend string // Configured installation or automatic selection.
	Model   string // Model override.
	Effort  string // Thinking level override.
	System  string // Stable instructions for this conversation.
}

// Session owns fixed backend settings and cache identity until its epoch ends.
type Session struct {
	Generate func(context.Context, string) (string, error) // Generate from a complete prompt without prior replies.
	Close    func()                                        // Release subprocess and private session storage.
}

// Runner selects and opens a backend for a fresh epoch.
type Runner interface {
	// OpenSuggestion transfers ownership to the caller.
	OpenSuggestion(ctx context.Context, req OpenRequest) (Session, error)
}
