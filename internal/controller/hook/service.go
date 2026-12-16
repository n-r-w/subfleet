package hook

import (
	"context"
	"io"
	"slices"
	"strings"
)

// Service dispatches hook commands to registered client adapters.
type Service struct {
	runner   Runner
	adapters map[string]Adapter
}

// New binds runner and indexes adapters by their normalized client name.
func New(runner Runner, adapters ...Adapter) *Service {
	indexed := make(map[string]Adapter, len(adapters))
	for _, a := range adapters {
		indexed[strings.ToLower(strings.TrimSpace(a.Name()))] = a
	}
	return &Service{
		runner:   runner,
		adapters: indexed,
	}
}

// Lookup returns the adapter registered for name.
func (s *Service) Lookup(name string) (Adapter, bool) {
	a, ok := s.adapters[strings.ToLower(strings.TrimSpace(name))]
	return a, ok
}

// Names returns registered client names in sorted order.
func (s *Service) Names() []string {
	names := make([]string, 0, len(s.adapters))
	for name := range s.adapters {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// RunHook executes a client hook with strict fail-open semantics: any error emits "{}\n" and returns nil.
func (s *Service) RunHook(
	ctx context.Context,
	clientName, event string,
	env Env,
	out io.Writer,
) error {
	if env.BoundSessionErr != nil {
		_, _ = io.WriteString(out, EmptyHookReply)
		//nolint:nilerr // Hooks fail open with {} on malformed session binding.
		return nil
	}
	adapter, ok := s.Lookup(clientName)
	if !ok {
		_, _ = io.WriteString(out, EmptyHookReply)
		return nil
	}
	reply, err := adapter.Hook(ctx, event, s.runner, env)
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
