package setup

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/mo"

	setupctrl "github.com/n-r-w/subfleet/internal/controller/setup"
)

// Service dispatches host-client setup requests to registered client installers.
type Service struct {
	resolveBinary func() (string, error)
	installers    map[string]Installer
}

var _ setupctrl.Usecase = (*Service)(nil)

// New indexes client installers by their normalized client name.
func New(resolveBinary func() (string, error), installers ...Installer) *Service {
	indexed := make(map[string]Installer, len(installers))
	for _, inst := range installers {
		indexed[setupctrl.NewClient(inst.Name()).Key] = inst
	}
	return &Service{
		resolveBinary: resolveBinary,
		installers:    indexed,
	}
}

// Names returns registered client names in sorted order.
func (s *Service) Names() []string {
	names := make([]string, 0, len(s.installers))
	for name := range s.installers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Setup dispatches req to the matching client installer and maps resulting actions back to the controller contract.
func (s *Service) Setup(ctx context.Context, req setupctrl.Request) ([]setupctrl.Action, error) {
	inst, ok := s.installers[req.Client.Key]
	if !ok {
		return nil, fmt.Errorf(
			"unsupported client %q (supported: %s)",
			req.Client.Original,
			strings.Join(s.Names(), ", "),
		)
	}

	opts := mapRequestToOptions(req)
	if !opts.Uninstall && strings.TrimSpace(opts.BinaryPath) == "" && s.resolveBinary != nil {
		exe, err := s.resolveBinary()
		if err != nil {
			return nil, fmt.Errorf("resolve subfleet executable path: %w", err)
		}
		opts.BinaryPath = exe
	}

	actions, err := inst.Setup(ctx, opts)
	if err != nil {
		return nil, err
	}
	return mapActionsToController(actions), nil
}

// mapRequestToOptions converts a controller setup request into installer options.
func mapRequestToOptions(req setupctrl.Request) Options {
	agentOpt := mo.None[OrchestratorAgent]()
	if agent, ok := req.OrchestratorAgent.Get(); ok {
		agentOpt = mo.Some(OrchestratorAgent{
			Name:            agent.Name,
			HasInstructions: agent.HasInstructions,
			Body:            agent.Body,
			ClientSettings:  agent.ClientSettings,
		})
	}
	return Options{
		Daemon: Daemon{
			URL:      req.URL,
			StateDir: req.StateDir,
		},
		BinaryPath:        req.BinaryPath,
		ConfigDir:         req.ConfigDir,
		DryRun:            req.DryRun,
		Uninstall:         req.Uninstall,
		OrchestratorAgent: agentOpt,
	}
}

// mapActionsToController converts installer actions into controller actions.
func mapActionsToController(actions []Action) []setupctrl.Action {
	out := make([]setupctrl.Action, len(actions))
	for i, action := range actions {
		out[i] = setupctrl.Action{
			Kind: setupctrl.ActionKind(action.Kind),
			Path: action.Path,
		}
	}
	return out
}
