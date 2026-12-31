package codex

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/requests"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Codex stateless catalog probe defaults, CLI arguments, and timeout cap.
const (
	catalogDefaultBin      = "codex"
	catalogProcessName     = "Codex"
	catalogProcessProtocol = "app-server"
	catalogAppServerArg    = "app-server"
	catalogStdioArg        = "--stdio"
	catalogProbeTimeout    = 15 * time.Second
)

// SupportsCatalogProbe reports whether settings can be probed side-effect-free for available models.
func (*Service) SupportsCatalogProbe(executionuc.ManagedSettings) bool { return true }

// SupportsLiveRefresh reports whether open Codex handles can rediscover capabilities on demand.
func (*Service) SupportsLiveRefresh(config.Backend) bool { return true }

// ProbeModelCatalog queries available Codex models without creating a persistent thread.
func (s *Service) ProbeModelCatalog(
	ctx context.Context,
	settings executionuc.ManagedSettings,
) (chat.CatalogSnapshot, error) {
	overrides, err := launch.Env(settings.Backend)
	if err != nil {
		return chat.CatalogSnapshot{}, codexsession.SanitizeError(err, "", settings.Backend.Env)
	}
	if argErr := launch.ValidateExtraArgs(settings.Backend.ExtraArgs); argErr != nil {
		return chat.CatalogSnapshot{}, codexsession.SanitizeError(argErr, "", overrides)
	}
	probeCtx, cancel := context.WithTimeout(ctx, catalogProbeTimeout)
	defer cancel()

	executable, ops, err := s.resolveProbeExecutable(probeCtx, settings.Backend, overrides)
	if err != nil {
		return chat.CatalogSnapshot{}, codexsession.SanitizeError(err, "", overrides)
	}

	args := append(slices.Clone(settings.Backend.ExtraArgs), catalogAppServerArg, catalogStdioArg)
	process, startErr := proc.StartProcess(
		probeCtx,
		catalogProcessName,
		catalogProcessProtocol,
		executable,
		"",
		args,
		overrides,
		nil,
	)
	if process == nil {
		return chat.CatalogSnapshot{}, codexsession.SanitizeError(
			attachContextCause(probeCtx, startErr),
			"",
			overrides,
		)
	}

	models, images, probeErr, closeErr := runCatalogProbeProcess(
		probeCtx,
		process,
		startErr,
		ops.answerRequest,
		s.clientVersion,
	)
	if probeErr != nil {
		combined := appendProbeStderr(attachContextCause(probeCtx, probeErr), process.Stderr())
		return chat.CatalogSnapshot{}, codexsession.SanitizeError(combined, "", overrides)
	}
	if closeErr != nil {
		const warnMsg, logKeyErr = "Codex catalog probe process teardown failed", "error"
		slog.WarnContext(ctx, warnMsg, logKeyErr, codexsession.SanitizeError(closeErr, "", overrides))
	}
	if len(models) == 0 {
		return chat.CatalogSnapshot{}, errors.New("no selectable Codex models returned")
	}
	return chat.CatalogSnapshot{
		Models:     models,
		Images:     images,
		ImageKnown: true,
	}, nil
}

// resolveProbeExecutable locates the Codex binary, probes its compatibility route, and validates extra_args.
func (s *Service) resolveProbeExecutable(
	ctx context.Context,
	backend config.Backend,
	overrides map[string]string,
) (string, operations, error) {
	bin := cmp.Or(backend.Bin, catalogDefaultBin)
	executable, err := proc.LookPath(bin, overrides)
	if err != nil {
		return "", operations{}, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return "", operations{}, fmt.Errorf("resolve Codex executable: %w", err)
	}
	binding, ops := compat.ProbeExecutable(ctx, executable, "", overrides, s.compatibility)
	if binding.Failure != nil {
		return "", operations{}, binding.Failure
	}
	if argErr := ops.validateExtraArgs(backend.ExtraArgs); argErr != nil {
		return "", operations{}, argErr
	}
	return executable, ops, nil
}

// runCatalogProbeProcess executes initialize and model/list over one short-lived app-server with single-close teardown.
func runCatalogProbeProcess(
	ctx context.Context,
	process *proc.Process,
	startErr error,
	answerRequest func(string) map[string]any,
	clientVersion string,
) (models []chat.Model, images map[string]chat.ImageLimits, probeErr, closeErr error) {
	scanCtx, cancelScan := context.WithCancel(context.WithoutCancel(ctx))
	frames := make(chan framing.Envelope)
	scanDone := make(chan struct{})
	var scanErr error
	go func() {
		defer close(scanDone)
		defer close(frames)
		scanErr = framing.ScanEnvelopes(scanCtx, process.Output, frames)
	}()

	// Single close owner guarantees process-group teardown and scanner exit on normal return or cancellation.
	var closeOnce sync.Once
	closeProcess := func() {
		closeOnce.Do(func() {
			cancelScan()
			closeErr = process.Close()
		})
	}
	stopCancel := context.AfterFunc(ctx, closeProcess)
	teardown := func() {
		stopCancel()
		closeProcess()
		<-scanDone
	}
	defer teardown()

	probeErr = startErr
	if probeErr == nil {
		if answerRequest == nil {
			answerRequest = requests.ServerReply
		}
		transport := codexsession.Transport{
			Process:       process,
			Frames:        frames,
			ReadScanErr:   func() error { return scanErr },
			AnswerRequest: answerRequest,
			OnLoss:        nil,
			OnUsage:       nil,
			OnRateLimits:  nil,
		}
		if initErr := codexsession.Initialize(ctx, &transport, clientVersion); initErr != nil {
			probeErr = initErr
		} else {
			models, images, probeErr = transport.ListModels(ctx, "")
		}
	}
	teardown()
	return models, images, probeErr, closeErr
}

// attachContextCause preserves ctx cancellation or deadline alongside probeErr when transport EOF won the race.
func attachContextCause(ctx context.Context, probeErr error) error {
	ctxErr := ctx.Err()
	if ctxErr == nil || errors.Is(probeErr, ctxErr) {
		return probeErr
	}
	return errors.Join(ctxErr, probeErr)
}

// appendProbeStderr appends drained stderr tail to err when not already present.
func appendProbeStderr(err error, stderr string) error {
	trimmed := strings.TrimSpace(stderr)
	if trimmed == "" || strings.Contains(err.Error(), trimmed) {
		return err
	}
	return fmt.Errorf("%w\n%s", err, trimmed)
}
