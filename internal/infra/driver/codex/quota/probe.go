package quota

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/requests"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// Codex one-shot app-server invocation and RPC request parameter constants.
const (
	defaultBin                     = "codex"
	processName                    = "Codex"
	processProtocol                = "app-server"
	appServerArg                   = "app-server"
	stdioArg                       = "--stdio"
	paramRefreshToken              = "refreshToken"
	paramExcludeResetCreditDetails = "excludeResetCreditDetails"
)

// Probe runs an isolated short-lived Codex app-server subprocess to read current quota.
func Probe(ctx context.Context, backend config.Backend, clientVersion string) (quotauc.ProbeResult, error) {
	overrides, err := effectiveEnv(backend)
	if err != nil {
		return quotauc.ProbeResult{}, err
	}
	home := resolveHomeWith(overrides, os.LookupEnv, os.UserHomeDir)
	if home.relative {
		return quotauc.ProbeResult{}, fmt.Errorf(
			"codex quota probe requires an absolute CODEX_HOME path, got relative path %q; "+
				"set codex_home or use an absolute CODEX_HOME",
			home.raw,
		)
	}

	args := append(slices.Clone(backend.ExtraArgs), appServerArg, stdioArg)
	process, startErr := proc.StartProcess(
		ctx,
		processName,
		processProtocol,
		cmp.Or(backend.Bin, defaultBin),
		"",
		args,
		overrides,
		nil,
	)
	if process == nil {
		return quotauc.ProbeResult{}, formatProbeError(ctx, startErr)
	}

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
	var closeErr error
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

	var result quotauc.ProbeResult
	var probeErr error
	if startErr != nil {
		probeErr = formatProbeError(ctx, startErr)
	} else {
		transport := codexsession.Transport{
			Process:       process,
			Frames:        frames,
			ReadScanErr:   func() error { return scanErr },
			AnswerRequest: requests.ServerReply,
			OnLoss:        nil,
			OnUsage:       nil,
			OnRateLimits:  nil,
		}
		result, probeErr = runProbeRPCs(ctx, &transport, clientVersion)
	}
	teardown()
	if probeErr != nil {
		return quotauc.ProbeResult{}, attachProbeDiagnostics(probeErr, closeErr, process.Stderr())
	}
	if closeErr != nil {
		const (
			warnMsg         = "Codex quota probe process teardown failed"
			logKeyCloseFail = "error"
		)
		slog.WarnContext(ctx, warnMsg, logKeyCloseFail, closeErr)
	}
	return result, nil
}

// attachProbeDiagnostics preserves stderr and unexpected teardown errors alongside probeErr without replacing it.
func attachProbeDiagnostics(probeErr, closeErr error, stderr string) error {
	if probeErr == nil {
		return nil
	}
	err := attachStderrDiagnostic(probeErr, stderr)
	if closeErr != nil {
		return errors.Join(err, fmt.Errorf("close Codex quota probe process: %w", closeErr))
	}
	return err
}

// attachStderrDiagnostic appends a drained process stderr tail to probe failures when not already present.
func attachStderrDiagnostic(err error, stderr string) error {
	if err == nil {
		return nil
	}
	trimmed := strings.TrimSpace(stderr)
	if trimmed == "" || strings.Contains(err.Error(), trimmed) {
		return err
	}
	return fmt.Errorf("%w\n%s", err, trimmed)
}

// runProbeRPCs executes initialize, account/read, and account/rateLimits/read without starting a thread.
func runProbeRPCs(
	ctx context.Context,
	transport *codexsession.Transport,
	clientVersion string,
) (quotauc.ProbeResult, error) {
	if initErr := codexsession.Initialize(ctx, transport, clientVersion); initErr != nil {
		return quotauc.ProbeResult{}, formatProbeError(ctx, initErr)
	}
	accountRaw, err := transport.Call(
		ctx,
		framing.AccountRead,
		map[string]bool{paramRefreshToken: false},
		ignoreNotification,
	)
	if err != nil {
		return quotauc.ProbeResult{}, formatProbeError(ctx, err)
	}
	status, err := classifyAccount(accountRaw)
	if err != nil {
		return quotauc.ProbeResult{}, err
	}
	if status == accountUnavailable {
		return quotauc.ProbeResult{
			Unavailable: true,
			Snapshot:    mo.None[domainquota.Snapshot](),
		}, nil
	}
	limitsRaw, err := transport.Call(
		ctx,
		framing.RateLimitsRead,
		map[string]bool{paramExcludeResetCreditDetails: true},
		ignoreNotification,
	)
	if err != nil {
		return quotauc.ProbeResult{}, formatProbeError(ctx, err)
	}
	snapshot, err := decodeRateLimitsRead(limitsRaw, time.Now().UTC())
	if err != nil {
		return quotauc.ProbeResult{}, err
	}
	return quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(snapshot),
	}, nil
}

// ignoreNotification discards unsolicited notifications during one-shot quota probes.
func ignoreNotification(framing.Envelope) error { return nil }
