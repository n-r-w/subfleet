package pi

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// SupportsCatalogProbe reports that Pi supports side-effect-free model catalog probing.
func (*Service) SupportsCatalogProbe(executionuc.ManagedSettings) bool { return true }

// SupportsLiveRefresh reports that open live Pi handles support capability refresh.
func (*Service) SupportsLiveRefresh(config.Backend) bool { return true }

// ProbeModelCatalog discovers available Pi models and image support without creating a session.
func (s *Service) ProbeModelCatalog(
	ctx context.Context,
	settings executionuc.ManagedSettings,
) (chat.CatalogSnapshot, error) {
	backend := settings.Backend
	if argErr := launch.ValidateProbeArgs(backend.ExtraArgs); argErr != nil {
		return chat.CatalogSnapshot{}, submission.RedactError(argErr, "", backend.Env, backend.ExtraArgs)
	}
	probeCtx, cancel := context.WithTimeout(ctx, submission.CatalogProbeTimeout)
	defer cancel()
	path, err := proc.LookPath(backend.Bin, backend.Env)
	if err != nil {
		return chat.CatalogSnapshot{}, submission.RedactError(err, "", backend.Env, backend.ExtraArgs)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return chat.CatalogSnapshot{}, submission.RedactError(
			fmt.Errorf("resolve Pi executable: %w", err), "", backend.Env, backend.ExtraArgs,
		)
	}
	binding, ops := compat.ProbeExecutable(probeCtx, path, "", backend.Env, s.compatibility)
	if binding.Failure != nil {
		return chat.CatalogSnapshot{}, submission.RedactError(binding.Failure, "", backend.Env, backend.ExtraArgs)
	}
	if argErr := ops.validateExtraArgs(backend.ExtraArgs); argErr != nil {
		return chat.CatalogSnapshot{}, submission.RedactError(argErr, "", backend.Env, backend.ExtraArgs)
	}
	return submission.ProbeCatalog(probeCtx, path, backend.Env, backend.ExtraArgs, settings.Choice.Model)
}
