package setup

import (
	"context"
	"fmt"
	"io"
	"strings"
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

// Run validates req, runs host-client setup through the use case, and writes reported actions to out.
func (s *Service) Run(ctx context.Context, req Request, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if req.Client.Key == "" {
		return fmt.Errorf(
			"unsupported client %q (supported: %s)",
			req.Client.Original,
			strings.Join(s.uc.Names(), ", "),
		)
	}
	actions, err := s.uc.Setup(ctx, req)
	if err != nil {
		return err
	}
	return writeActions(out, actions, req.DryRun)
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
