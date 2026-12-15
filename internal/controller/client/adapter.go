// Package client provides the adapter contract and shared runtime for client setup and hooks.
package client

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/samber/mo"
)

const (
	// EmptyHookReply is the fail-open no-op JSON object returned by hooks.
	EmptyHookReply = "{}\n"
)

// OrchestratorAgent describes a Subfleet-managed orchestrator agent definition for client setup.
type OrchestratorAgent struct {
	Name        string
	Description string
	Tools       mo.Option[[]string]
	Body        string
}

// SetupOptions controls how a client adapter updates local host configuration.
type SetupOptions struct {
	BinaryPath        string
	ConfigDir         string
	DryRun            bool
	Uninstall         bool
	OrchestratorAgent mo.Option[OrchestratorAgent]
}

// HookEnv carries runtime dependencies shared across client hook adapters.
type HookEnv struct {
	Stdin          io.Reader
	BoundSession   mo.Option[string]
	Daemon         *Daemon
	Store          *StateStore
	ManagedByHooks bool
}

//go:generate go tool mockgen -source=adapter.go -destination=adapter_mock_test.go -package=client -build_constraint=!integration

// Adapter integrates one orchestrator client with Subfleet setup and lifecycle hooks.
type Adapter interface {
	Name() string
	Setup(ctx context.Context, opts SetupOptions, out io.Writer) error
	Hook(ctx context.Context, event string, env HookEnv) ([]byte, error)
}

// Registry dispatches setup and hook commands to registered client adapters.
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

// RunSetup runs setup or uninstall for the named client adapter.
func (r *Registry) RunSetup(ctx context.Context, clientName string, opts SetupOptions, out io.Writer) error {
	adapter, ok := r.Lookup(clientName)
	if !ok {
		return fmt.Errorf("unsupported client %q (supported: %s)", clientName, strings.Join(r.Names(), ", "))
	}
	return adapter.Setup(ctx, opts, out)
}

// RunHook executes a client hook with strict fail-open semantics: any error emits "{}\n" and returns nil.
func (r *Registry) RunHook(
	ctx context.Context,
	clientName, event string,
	env HookEnv,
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
