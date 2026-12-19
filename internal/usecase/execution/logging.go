package execution

import (
	"cmp"
	"context"
	"log/slog"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	// sessionReserved logs initial session launch reservation.
	sessionReserved = "session reserved"
	// sessionResuming logs cold continuation of a suspended session.
	sessionResuming = "session resuming"
	// sessionAccepted logs durable backend acceptance of a turn.
	sessionAccepted = "turn accepted"
	// sessionTurnQueued logs queued steering input awaiting backend delivery.
	sessionTurnQueued = "turn queued"
	// sessionTurnSteered logs durable steering takeover of an active turn.
	sessionTurnSteered = "turn steered"
	// sessionSettled logs committed non-error turn completion.
	sessionSettled = "turn settled"
	// sessionFailed logs a committed turn failure.
	sessionFailed = "turn failed"
	// sessionBackendBound logs native backend session identity binding.
	sessionBackendBound = "backend session bound"
	// sessionBackendLost logs unexpected backend exit or observation loss outside an active turn.
	sessionBackendLost = "backend lost"
	// sessionReleased logs runtime cleanup and session release.
	sessionReleased = "session released"
	// sessionWriteFault logs a SQLite persistence failure during a turn transition.
	sessionWriteFault = "session write failed; backend detached"
	// sessionRestoredOne logs reconciliation of one durable session during startup.
	sessionRestoredOne = "session restored"
	// sessionRecoveryFailed logs a durable session that could not be reattached on startup.
	sessionRecoveryFailed = "session recovery failed"
	// sessionRestoredAll logs summary counts after startup reconciliation.
	sessionRestoredAll = "sessions restored"

	// turnKindStart marks the initial prompt of a new session.
	turnKindStart = "start"
	// turnKindSend marks a follow-up sent to a live idle handle.
	turnKindSend = "send"
	// turnKindResume marks a follow-up that relaunches a cold session.
	turnKindResume = "resume"
	// turnKindSteer marks a follow-up sent while a turn is already running.
	turnKindSteer = "steer"

	// Structured attribute keys emitted across session lifecycle logs.
	logKeySessionID   = "session_id"
	logKeyAgent       = "agent"
	logKeyBackend     = "backend"
	logKeyDriver      = "driver"
	logKeyHandler     = "handler"
	logKeyVersion     = "version"
	logKeyModel       = "model"
	logKeyThinking    = "thinking"
	logKeyInitiator   = "initiator"
	logKeyDepth       = "depth"
	logKeyCWD         = "cwd"
	logKeyDescription = "description"
	logKeyBackendID   = "backend_session_id"
	logKeyTurn        = "turn"
	logKeyKind        = "kind"
	logKeyOutcome     = "outcome"
	logKeyStatus      = "status"
	logKeyDuration    = "duration"
	logKeyCode        = "code"
	logKeyUncertain   = "uncertain"
	logKeyEvent       = "event"
	logKeyReason      = "reason"
	logKeyReattached  = "reattached"
	logKeyError       = "error"

	// baseLogAttrCap preallocates typical lifecycle attribute slices without reallocating.
	baseLogAttrCap = 12
)

// baseLogAttrs returns the common session identity attributes shared across lifecycle log records.
func (a *actor) baseLogAttrs() []slog.Attr {
	attrs := make([]slog.Attr, 0, baseLogAttrCap)
	attrs = append(attrs, slog.String(logKeySessionID, a.view.ID))
	if agent := cmp.Or(a.view.Agent, a.saved.Request.Agent); agent != "" {
		attrs = append(attrs, slog.String(logKeyAgent, agent))
	}
	if a.saved.Backend != "" {
		attrs = append(attrs, slog.String(logKeyBackend, a.saved.Backend))
	}
	return attrs
}

// logReserved emits the operator launch record for a newly reserved session.
func (a *actor) logReserved(ctx context.Context) {
	attrs := a.baseLogAttrs()
	attrs = appendOptionalString(attrs, logKeyDriver, string(a.saved.Prepared.Driver))
	attrs = appendOptionalString(attrs, logKeyHandler, a.saved.Prepared.HandlerID)
	attrs = appendOptionalString(attrs, logKeyVersion, a.saved.Prepared.InstalledVersion)
	attrs = appendOptionalString(attrs, logKeyModel, a.saved.Model)
	attrs = appendOptionalString(attrs, logKeyThinking, a.saved.Thinking)
	attrs = appendOptionalString(attrs, logKeyInitiator, a.saved.Initiator)
	attrs = append(attrs, slog.Uint64(logKeyDepth, a.saved.Request.Depth))
	attrs = appendOptionalString(attrs, logKeyCWD, a.saved.Request.PhysicalCWD)
	attrs = appendOptionalString(attrs, logKeyDescription, a.view.Description)
	slog.LogAttrs(ctx, slog.LevelInfo, sessionReserved, attrs...)
}

// logResuming emits the operator record when a cold session relaunches its backend process.
func (a *actor) logResuming(ctx context.Context, turn int64) {
	attrs := a.baseLogAttrs()
	attrs = appendOptionalString(attrs, logKeyDriver, string(a.saved.Prepared.Driver))
	attrs = appendOptionalString(attrs, logKeyHandler, a.saved.Prepared.HandlerID)
	attrs = appendOptionalString(attrs, logKeyVersion, a.saved.Prepared.InstalledVersion)
	attrs = appendOptionalString(attrs, logKeyBackendID, a.saved.Request.BackendID)
	attrs = append(attrs, slog.Int64(logKeyTurn, turn))
	slog.LogAttrs(ctx, slog.LevelInfo, sessionResuming, attrs...)
}

// logTurnAccepted emits the operator record when a backend durably accepts or steers a turn.
func (a *actor) logTurnAccepted(ctx context.Context, kind string, steered bool) {
	msg := sessionAccepted
	if steered {
		msg = sessionTurnSteered
		kind = turnKindSteer
	} else if kind == "" {
		kind = turnKindSend
	}
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.Int64(logKeyTurn, a.saved.PromptNumber),
		slog.String(logKeyKind, kind),
	)
	attrs = appendOptionalString(attrs, logKeyBackendID, a.saved.Request.BackendID)
	slog.LogAttrs(ctx, slog.LevelInfo, msg, attrs...)
}

// logTurnQueued emits the operator record when a follow-up is queued behind a running turn.
func (a *actor) logTurnQueued(ctx context.Context, turn int64) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs, slog.Int64(logKeyTurn, turn))
	slog.LogAttrs(ctx, slog.LevelInfo, sessionTurnQueued, attrs...)
}

// logSettledOutcome logs a committed settlement and, when present, any failed queued steering turn.
func (a *actor) logSettledOutcome(
	ctx context.Context,
	view delegation.View,
	failed bool,
	startedAt, settledAt time.Time,
) {
	if failed {
		a.logSettledFailure(ctx, view, startedAt, settledAt)
		return
	}
	a.logTurnSettled(ctx, view, startedAt, settledAt)
}

// logTurnSettled emits the operator record for a completed or stopped turn.
func (a *actor) logTurnSettled(ctx context.Context, view delegation.View, startedAt, settledAt time.Time) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.Int64(logKeyTurn, a.saved.PromptNumber),
		slog.String(logKeyOutcome, string(view.Outcome.OrEmpty())),
		slog.String(logKeyStatus, string(view.Status)),
	)
	attrs = appendDuration(attrs, startedAt, settledAt)
	slog.LogAttrs(ctx, slog.LevelInfo, sessionSettled, attrs...)
}

// logSettledFailure emits the operator warning log for a committed failed turn.
func (a *actor) logSettledFailure(ctx context.Context, view delegation.View, startedAt, settledAt time.Time) {
	failure := view.Failure.OrEmpty()
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.Int64(logKeyTurn, a.saved.PromptNumber),
		slog.String(logKeyCode, failure.Code),
		slog.String(logKeyStatus, string(view.Status)),
	)
	attrs = appendDuration(attrs, startedAt, settledAt)
	attrs = append(attrs, slog.Any(logKeyError, failure))
	slog.LogAttrs(ctx, slog.LevelWarn, sessionFailed, attrs...)
}

// logTurnFailure emits the operator warning log for a failed submission or interrupted turn.
func (a *actor) logTurnFailure(ctx context.Context, failure execution.FailureError) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.Int64(logKeyTurn, a.saved.PromptNumber),
		slog.String(logKeyCode, failure.Code),
		slog.String(logKeyStatus, string(a.view.Status)),
		slog.Bool(logKeyUncertain, failure.Uncertain),
		slog.Any(logKeyError, failure),
	)
	slog.LogAttrs(ctx, slog.LevelWarn, sessionFailed, attrs...)
}

// logBackendBound records the native backend conversation ID once committed.
func (a *actor) logBackendBound(ctx context.Context, id string) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs, slog.String(logKeyBackendID, id))
	slog.LogAttrs(ctx, slog.LevelDebug, sessionBackendBound, attrs...)
}

// logBackendLoss records an unexpected process exit or observation drop after a turn already settled.
func (a *actor) logBackendLoss(ctx context.Context, kind execution.EventKind, cause error) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.String(logKeyEvent, string(kind)),
		slog.String(logKeyStatus, string(a.view.Status)),
		slog.Any(logKeyError, cause),
	)
	slog.LogAttrs(ctx, slog.LevelWarn, sessionBackendLost, attrs...)
}

// logReleased emits the operator record after releasing a session handle or retained runtime.
func (a *actor) logReleased(ctx context.Context, reason releaseReason, cause error) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.String(logKeyReason, string(reason)),
		slog.String(logKeyStatus, string(a.view.Status)),
	)
	if outcome, ok := a.view.Outcome.Get(); ok {
		attrs = append(attrs, slog.String(logKeyOutcome, string(outcome)))
	}
	level := slog.LevelInfo
	if cause != nil {
		level = slog.LevelWarn
		attrs = append(attrs, slog.Any(logKeyError, cause))
	}
	slog.LogAttrs(ctx, level, sessionReleased, attrs...)
}

// logWriteFault emits the operator error record when SQLite rejects a turn transition.
func (a *actor) logWriteFault(ctx context.Context, event execution.EventKind, cause error) {
	attrs := a.baseLogAttrs()
	attrs = append(attrs,
		slog.Int64(logKeyTurn, a.saved.PromptNumber),
		slog.String(logKeyEvent, string(event)),
		slog.String(logKeyCode, codeStorage),
		slog.Any(logKeyError, cause),
	)
	slog.LogAttrs(ctx, slog.LevelError, sessionWriteFault, attrs...)
}

// logRecovered emits the startup reconciliation outcome for one durable session.
func (a *actor) logRecovered(ctx context.Context, reattached bool, cause error) {
	attrs := a.baseLogAttrs()
	attrs = appendOptionalString(attrs, logKeyDriver, string(a.saved.Prepared.Driver))
	attrs = append(attrs,
		slog.String(logKeyStatus, string(a.view.Status)),
		slog.Bool(logKeyReattached, reattached),
	)
	if outcome, ok := a.view.Outcome.Get(); ok {
		attrs = append(attrs, slog.String(logKeyOutcome, string(outcome)))
	}
	if cause != nil {
		attrs = append(attrs, slog.Any(logKeyError, cause))
		slog.LogAttrs(ctx, slog.LevelWarn, sessionRecoveryFailed, attrs...)
		return
	}
	slog.LogAttrs(ctx, slog.LevelInfo, sessionRestoredOne, attrs...)
}

// appendOptionalString appends a string attribute only when value is non-empty.
func appendOptionalString(attrs []slog.Attr, key, value string) []slog.Attr {
	if value == "" {
		return attrs
	}
	return append(attrs, slog.String(key, value))
}

// appendDuration appends a millisecond-rounded duration attribute when startedAt is set.
func appendDuration(attrs []slog.Attr, startedAt, finishedAt time.Time) []slog.Attr {
	if startedAt.IsZero() {
		return attrs
	}
	d := max(0, finishedAt.Sub(startedAt)).Round(time.Millisecond)
	return append(attrs, slog.Duration(logKeyDuration, d))
}
