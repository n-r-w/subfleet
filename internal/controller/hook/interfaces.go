// Package hook provides the adapter contract, fail-open dispatcher, and runner boundary for client lifecycle hooks.
package hook

import (
	"context"
	"io"

	"github.com/samber/mo"
)

const (
	// EmptyHookReply is the fail-open no-op JSON object returned by hooks.
	EmptyHookReply = "{}\n"

	// MaxHookPayload bounds stdin read from client lifecycle hook invocations.
	MaxHookPayload = 4 << 20
)

// Env carries per-invocation runtime inputs shared across client hook adapters.
type Env struct {
	// Stdin supplies the raw JSON hook payload emitted by the client.
	Stdin io.Reader
	// BoundSession holds the session ID from the client environment when present.
	BoundSession mo.Option[string]
	// BoundSessionErr records a malformed session binding error for fail-open handling.
	BoundSessionErr error
	// ManagedByHooks reports whether Subfleet lifecycle hooks manage this client.
	ManagedByHooks bool
}

// SessionStartInput describes a provider-neutral client hook SessionStart invocation.
type SessionStartInput struct {
	// InheritsInstructions reports whether the new session inherits parent instructions.
	InheritsInstructions bool
	// IncludeInstructions requests bootstrap instructions in the hook reply.
	IncludeInstructions bool
	// ConversationID identifies the client conversation for token binding.
	ConversationID string
	// CWD is the client's working directory for the session.
	CWD string
	// BoundSession holds the session ID from the client environment when present.
	BoundSession mo.Option[string]
	// ManagedByHooks reports whether Subfleet lifecycle hooks manage this client.
	ManagedByHooks bool
	// CheckpointSource identifies the event or origin of any restored checkpoint.
	CheckpointSource string
}

// RestoreInput describes a provider-neutral client hook Restore invocation.
type RestoreInput struct {
	// RetainsInstructions reports whether the restored session kept prior instructions.
	RetainsInstructions bool
	// IncludeInstructions requests bootstrap instructions in the hook reply.
	IncludeInstructions bool
	// ConversationID identifies the client conversation being restored.
	ConversationID string
	// CWD is the client's working directory for the session.
	CWD string
	// BoundSession holds the session ID from the client environment when present.
	BoundSession mo.Option[string]
	// ManagedByHooks reports whether Subfleet lifecycle hooks manage this client.
	ManagedByHooks bool
	// RequireCheckpoint fails restoration when no checkpoint exists for the conversation.
	RequireCheckpoint bool
	// CheckpointSource identifies the event or origin triggering restoration.
	CheckpointSource string
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=hook -build_constraint=!integration

// Runner executes provider-neutral client lifecycle hook orchestration.
type Runner interface {
	SessionStart(ctx context.Context, req SessionStartInput) (string, error)
	RecordToken(conversationID, token string) error
	Restore(ctx context.Context, req RestoreInput) (string, error)
}

// Adapter integrates one orchestrator client's JSON envelope with Subfleet lifecycle hooks.
type Adapter interface {
	Name() string
	Hook(ctx context.Context, event string, runner Runner, env Env) ([]byte, error)
}
