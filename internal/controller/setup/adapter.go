// Package setup provides the adapter contract and registry for one-time host client setup.
package setup

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/samber/mo"
)

// OrchestratorAgent describes a Subfleet-managed orchestrator agent definition for client setup.
type OrchestratorAgent struct {
	Name            string
	HasInstructions bool
	Body            string
	ClientSettings  mo.Option[[]byte]
}

// Options controls how a client adapter updates local host configuration.
type Options struct {
	BinaryPath        string
	ConfigDir         string
	DryRun            bool
	Uninstall         bool
	OrchestratorAgent mo.Option[OrchestratorAgent]
}

//go:generate go tool mockgen -source=adapter.go -destination=adapter_mock_test.go -package=setup -build_constraint=!integration

// Adapter integrates one orchestrator client with Subfleet host setup.
type Adapter interface {
	Name() string
	Setup(ctx context.Context, opts Options, out io.Writer) error
}

// Registry dispatches setup commands to registered client adapters.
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
func (r *Registry) RunSetup(ctx context.Context, clientName string, opts Options, out io.Writer) error {
	adapter, ok := r.Lookup(clientName)
	if !ok {
		return fmt.Errorf("unsupported client %q (supported: %s)", clientName, strings.Join(r.Names(), ", "))
	}
	return adapter.Setup(ctx, opts, out)
}
