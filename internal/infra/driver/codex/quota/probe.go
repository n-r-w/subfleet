package quota

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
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

// Codex one-shot app-server invocation, RPC parameters, and user-facing diagnostic templates.
const (
	defaultBin                     = "codex"
	processName                    = "Codex"
	processProtocol                = "app-server"
	appServerArg                   = "app-server"
	stdioArg                       = "--stdio"
	paramRefreshToken              = "refreshToken"
	paramExcludeResetCreditDetails = "excludeResetCreditDetails"
	timeoutBaseMessage             = "Codex quota check timed out"
	timeoutAfterFormat             = "Codex quota check timed out after %ds"
	missingBinFormat               = "Codex CLI executable %q was not found"
	exitStatusFormat               = "Codex CLI exited with status %d"
	unexpectedCloseMessage         = "Codex quota check failed because the CLI closed the connection unexpectedly"
	rpcFallbackMessage             = "Codex quota request failed"
)

// Probe runs an isolated short-lived Codex app-server subprocess to read current quota.
func Probe(ctx context.Context, backend config.Backend, clientVersion string) (quotauc.ProbeResult, error) {
	var attemptTimeout time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		attemptTimeout = time.Until(deadline)
	}
	overrides, err := effectiveEnv(backend)
	if err != nil {
		return quotauc.ProbeResult{}, quotauc.PermanentProbeError(err)
	}
	home := resolveHomeWith(overrides, os.LookupEnv, os.UserHomeDir)
	if home.relative {
		return quotauc.ProbeResult{}, quotauc.PermanentProbeError(fmt.Errorf(
			"codex quota probe requires an absolute CODEX_HOME path, got relative path %q; "+
				"set codex_home or use an absolute CODEX_HOME",
			home.raw,
		))
	}

	bin := cmp.Or(backend.Bin, defaultBin)
	args := append(slices.Clone(backend.ExtraArgs), appServerArg, stdioArg)
	process, startErr := proc.StartProcess(
		ctx,
		processName,
		processProtocol,
		bin,
		"",
		args,
		overrides,
		nil,
	)
	if process == nil {
		return quotauc.ProbeResult{}, finalizeProbeError(ctx, startErr, nil, "", bin, attemptTimeout)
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
	var permanent bool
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
		result, permanent, probeErr = runProbeRPCs(ctx, &transport, clientVersion)
	}
	teardown()
	if probeErr != nil {
		finalErr := finalizeProbeError(ctx, probeErr, closeErr, process.Stderr(), bin, attemptTimeout)
		if permanent {
			return quotauc.ProbeResult{}, quotauc.PermanentProbeError(finalErr)
		}
		return quotauc.ProbeResult{}, finalErr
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

// finalizeProbeError translates Go runtime and transport wrappers into user-facing text while preserving raw causes.
func finalizeProbeError(
	ctx context.Context,
	probeErr, closeErr error,
	stderr, bin string,
	attemptTimeout time.Duration,
) error {
	if probeErr == nil {
		return nil
	}
	rawCause := probeErr
	if closeErr != nil {
		rawCause = errors.Join(rawCause, fmt.Errorf("close Codex quota probe process: %w", closeErr))
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		if errors.Is(rawCause, context.Canceled) {
			return rawCause
		}
		return errors.Join(context.Canceled, rawCause)
	}
	trimmedStderr := strings.TrimSpace(stderr)
	if errors.Is(probeErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		msg := formatTimeoutMessage(attemptTimeout)
		if trimmedStderr != "" {
			msg += "\n" + trimmedStderr
		}
		cause := rawCause
		if !errors.Is(cause, context.DeadlineExceeded) {
			cause = errors.Join(context.DeadlineExceeded, rawCause)
		}
		return &probeError{
			message: msg,
			cause:   cause,
		}
	}
	if errors.Is(probeErr, exec.ErrNotFound) {
		return quotauc.PermanentProbeError(&probeError{
			message: fmt.Sprintf(missingBinFormat, bin),
			cause:   rawCause,
		})
	}
	if formatted, ok := errors.AsType[*probeError](probeErr); ok {
		cause := formatted.cause
		if cause == nil {
			cause = rawCause
		} else if closeErr != nil {
			cause = errors.Join(cause, fmt.Errorf("close Codex quota probe process: %w", closeErr))
		}
		return &probeError{
			message: appendStderrIfMissing(formatted.message, trimmedStderr),
			cause:   cause,
		}
	}
	return &probeError{
		message: classifyProbeMessage(probeErr, trimmedStderr),
		cause:   rawCause,
	}
}

// classifyProbeMessage turns non-timeout, non-RPC probe failures into user-facing text preserving stderr and OS errors.
func classifyProbeMessage(probeErr error, trimmedStderr string) string {
	if trimmedStderr != "" {
		return trimmedStderr
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](probeErr); ok {
		return fmt.Sprintf(exitStatusFormat, exitErr.ExitCode())
	}
	if pathErr, ok := errors.AsType[*os.PathError](probeErr); ok {
		return pathErr.Error()
	}
	return unexpectedCloseMessage
}

// formatTimeoutMessage renders a plain timeout description without Go context jargon.
func formatTimeoutMessage(timeout time.Duration) string {
	if timeout >= time.Second {
		return fmt.Sprintf(timeoutAfterFormat, int(timeout.Round(time.Second)/time.Second))
	}
	return timeoutBaseMessage
}

// appendStderrIfMissing appends a drained stderr tail only when not already included in message.
func appendStderrIfMissing(message, trimmedStderr string) string {
	if trimmedStderr == "" || strings.Contains(message, trimmedStderr) {
		return message
	}
	if message == "" {
		return trimmedStderr
	}
	return message + "\n" + trimmedStderr
}

// runProbeRPCs executes initialize, account/read, and account/rateLimits/read without starting a thread.
func runProbeRPCs(
	ctx context.Context,
	transport *codexsession.Transport,
	clientVersion string,
) (result quotauc.ProbeResult, permanent bool, err error) {
	if initErr := codexsession.Initialize(ctx, transport, clientVersion); initErr != nil {
		return quotauc.ProbeResult{}, false, formatProbeError(ctx, initErr)
	}
	accountRaw, err := transport.Call(
		ctx,
		framing.AccountRead,
		map[string]bool{paramRefreshToken: false},
		ignoreNotification,
	)
	if err != nil {
		return quotauc.ProbeResult{}, false, formatProbeError(ctx, err)
	}
	status, err := classifyAccount(accountRaw)
	if err != nil {
		return quotauc.ProbeResult{}, true, &probeError{
			message: err.Error(),
			cause:   err,
		}
	}
	if status == accountUnavailable {
		return quotauc.ProbeResult{
			Unavailable: true,
			Snapshot:    mo.None[domainquota.Snapshot](),
		}, false, nil
	}
	limitsRaw, err := transport.Call(
		ctx,
		framing.RateLimitsRead,
		map[string]bool{paramExcludeResetCreditDetails: true},
		ignoreNotification,
	)
	if err != nil {
		_, isRPC := errors.AsType[framing.RPCError](err)
		return quotauc.ProbeResult{}, status == accountUnauthenticated && isRPC, formatProbeError(ctx, err)
	}
	snapshot, err := decodeRateLimitsRead(limitsRaw, time.Now().UTC())
	if err != nil {
		return quotauc.ProbeResult{}, true, &probeError{
			message: err.Error(),
			cause:   err,
		}
	}
	return quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(snapshot),
	}, false, nil
}

// ignoreNotification discards unsolicited notifications during one-shot quota probes.
func ignoreNotification(framing.Envelope) error { return nil }
