package setup

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/samber/mo"
)

const (
	// actionOutputFormat formats one reported setup action line.
	actionOutputFormat = "%s: %s%s\n"

	// dryRunSuffix marks reported actions when running in dry-run mode.
	dryRunSuffix = " (dry-run)"
)

// Service validates CLI setup inputs, delegates to the setup use case, and writes formatted action lines.
type Service struct {
	uc Usecase
}

// New constructs a CLI setup controller backed by uc.
func New(uc Usecase) *Service {
	return &Service{uc: uc}
}

// Names returns supported host client names in sorted order.
func (s *Service) Names() []string {
	return s.uc.Names()
}

// RunCommand resolves orchestrator configuration for cmd and delegates to Run.
func (s *Service) RunCommand(ctx context.Context, cmd Command, out io.Writer) error {
	agentOpt, err := buildOrchestratorAgent(cmd.Orchestrator, cmd.Client, cmd.Uninstall)
	if err != nil {
		return err
	}
	return s.Run(ctx, Request{
		Client:            cmd.Client,
		BinaryPath:        "",
		ConfigDir:         cmd.ConfigDir,
		DryRun:            cmd.DryRun,
		Uninstall:         cmd.Uninstall,
		OrchestratorAgent: agentOpt,
	}, out)
}

// Run validates req, runs host-client setup through the use case, and writes reported actions to out.
func (s *Service) Run(ctx context.Context, req Request, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(req.Client) == "" {
		return fmt.Errorf("unsupported client %q (supported: %s)", req.Client, strings.Join(s.uc.Names(), ", "))
	}
	actions, err := s.uc.Setup(ctx, req)
	if err != nil {
		return err
	}
	return writeActions(out, actions, req.DryRun)
}

// buildOrchestratorAgent maps loaded orchestrator configuration into client setup options.
func buildOrchestratorAgent(
	cfgOpt mo.Option[OrchestratorConfig],
	clientName string,
	uninstall bool,
) (mo.Option[OrchestratorAgent], error) {
	cfg, ok := cfgOpt.Get()
	if !ok {
		return mo.None[OrchestratorAgent](), nil
	}
	body := ""
	if !uninstall && cfg.ResolveBody != nil {
		resolvedBody, err := cfg.ResolveBody()
		if err != nil {
			return mo.None[OrchestratorAgent](), fmt.Errorf("resolve orchestrator instructions: %w", err)
		}
		body = resolvedBody
	}
	clientSettingsOpt := mo.None[[]byte]()
	if raw, hasClient := cfg.Clients[strings.ToLower(strings.TrimSpace(clientName))]; hasClient {
		clientSettingsOpt = mo.Some(raw)
	}
	return mo.Some(OrchestratorAgent{
		Name:            cfg.Name,
		HasInstructions: cfg.HasInstructions,
		Body:            body,
		ClientSettings:  clientSettingsOpt,
	}), nil
}

// writeActions formats each reported action to out using the exact CLI status line format.
func writeActions(out io.Writer, actions []Action, dryRun bool) error {
	if out == nil {
		return nil
	}
	suffix := ""
	if dryRun {
		suffix = dryRunSuffix
	}
	for _, action := range actions {
		if _, err := fmt.Fprintf(out, actionOutputFormat, action.Kind, action.Path, suffix); err != nil {
			return fmt.Errorf("write setup action output: %w", err)
		}
	}
	return nil
}
