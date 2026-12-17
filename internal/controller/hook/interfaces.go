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
	Stdin           io.Reader
	BoundSession    mo.Option[string]
	BoundSessionErr error
	ManagedByHooks  bool
}

// SessionStartInput describes a provider-neutral client hook SessionStart invocation.
type SessionStartInput struct {
	InheritsInstructions bool
	IncludeInstructions  bool
	ConversationID       string
	CWD                  string
	BoundSession         mo.Option[string]
	ManagedByHooks       bool
	CheckpointSource     string
}

// RestoreInput describes a provider-neutral client hook Restore invocation.
type RestoreInput struct {
	RetainsInstructions    bool
	IncludeInstructions    bool
	ConversationID         string
	CWD                    string
	BoundSession           mo.Option[string]
	ManagedByHooks         bool
	RequireCheckpoint      bool
	CheckpointSource       string
	FallbackToSessionStart bool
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
