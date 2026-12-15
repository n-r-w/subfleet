// Package hook provides the adapter contract, fail-open registry, and shared runtime for client lifecycle hooks.
package hook

import (
	"context"
	"io"
	"slices"
	"strings"

	"github.com/samber/mo"
)

const (
	// EmptyHookReply is the fail-open no-op JSON object returned by hooks.
	EmptyHookReply = "{}\n"
)

// Env carries runtime dependencies shared across client hook adapters.
type Env struct {
	Stdin          io.Reader
	BoundSession   mo.Option[string]
	Daemon         *Daemon
	Store          *StateStore
	ManagedByHooks bool
}

//go:generate go tool mockgen -source=adapter.go -destination=adapter_mock_test.go -package=hook -build_constraint=!integration

// Adapter integrates one orchestrator client with Subfleet lifecycle hooks.
type Adapter interface {
	Name() string
	Hook(ctx context.Context, event string, env Env) ([]byte, error)
}

// Registry dispatches hook commands to registered client adapters.
type Registry struct {
	adapters map[string]Adapter
}

// NewRegistry indexes adapters by their normalized client name.
func NewRegistry(adapters ...Adapter) *Registry {
	indexed := make(map[string]Adapter, len(adapters))
	for _, a := range adapters {
		indexed[strings.ToLower(strings.TrimSpace(a.Name()))] = a
	}
	return &Registry{adapters: indexed}
}

// Lookup returns the adapter registered for name.
func (r *Registry) Lookup(name string) (Adapter, bool) {
	a, ok := r.adapters[strings.ToLower(strings.TrimSpace(name))]
	return a, ok
}

// Names returns registered client names in sorted order.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.adapters))
	for name := range r.adapters {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// RunHook executes a client hook with strict fail-open semantics: any error emits "{}\n" and returns nil.
func (r *Registry) RunHook(
	ctx context.Context,
	clientName, event string,
	env Env,
	out io.Writer,
) error {
	adapter, ok := r.Lookup(clientName)
	if !ok {
		_, _ = io.WriteString(out, EmptyHookReply)
		return nil
	}
	reply, err := adapter.Hook(ctx, event, env)
	if err != nil || len(reply) == 0 {
		_, _ = io.WriteString(out, EmptyHookReply)
		//nolint:nilerr // Hooks are strictly fail-open and always exit 0 with {}.
		return nil
	}
	_, _ = out.Write(reply)
	if reply[len(reply)-1] != '\n' {
		_, _ = io.WriteString(out, "\n")
	}
	return nil
}
