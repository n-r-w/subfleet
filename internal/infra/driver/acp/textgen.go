package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Isolation prefixes, wire constants, and output bounds for stateless one-shot ACP text generation.
const (
	textGenTempPrefix          = "subfleet-acp-textgen-"
	textGenSessionID           = "textgen"
	textGenOutputLimit         = 64 << 10
	textGenPromptSeparator     = "\n\n"
	textGenExitDrainLimit      = 2 * time.Second
	textGenBriefDrainLimit     = 200 * time.Millisecond
	textGenStopReasonMaxTokens = "max_tokens"
	textGenDiagMaxTokens       = "model reached its output token limit before finishing"
	textGenDiagCancelled       = "generation was canceled by the backend"
	textGenDiagStopped         = "backend stopped before finishing the response"
	logTextGenRemoveDirFailed  = "remove ACP one-shot temp directory failed"
	logTextGenCloseSessFailed  = "close ACP one-shot session failed"
	logTextGenCloseProcFailed  = "close ACP one-shot process failed"
)

// textGenUpdateEnvelope decodes the sessionUpdate discriminator from an ACP session/update payload.
type textGenUpdateEnvelope struct {
	// Update carries the raw session/update variant object.
	Update struct {
		// SessionUpdate names the update variant (for example, tool_call or agent_message_chunk).
		SessionUpdate string `json:"sessionUpdate"`
	} `json:"update"`
}

// CheckTextGen reports whether an ACP backend configuration is eligible for isolated one-shot text generation.
func (s *Service) CheckTextGen(backend policy.Backend) error {
	reg, err := s.lookupProfile(backend.Profile)
	if err != nil {
		return err
	}
	if checker, ok := reg.Profile.(TextGenProfile); ok {
		return checker.ValidateTextGen(backend)
	}
	return nil
}

// GenerateText runs a single guarded turn and immediately retires the peer.
func (s *Service) GenerateText(ctx context.Context, req textgenuc.Request) (string, error) {
	epoch, err := s.OpenShadow(ctx, req)
	if err != nil {
		return "", err
	}
	defer epoch.Close()
	return epoch.Append(ctx, req.Prompt)
}

// OpenShadow starts one isolated ACP peer and transfers teardown ownership on success.
func (s *Service) OpenShadow(ctx context.Context, req textgenuc.Request) (shadow textgenuc.Shadow, err error) {
	reg, err := s.lookupProfile(req.Backend.Profile)
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	if checker, ok := reg.Profile.(TextGenProfile); ok {
		if checkErr := checker.ValidateTextGen(req.Backend); checkErr != nil {
			return textgenuc.Shadow{}, checkErr
		}
	}
	env := mergeProfileEnv(reg.DefaultEnv, req.Backend.Env)
	resolvedBin, err := resolveTextGenBinary(req.Backend.Bin, env)
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	dir, err := os.MkdirTemp("", textGenTempPrefix)
	if err != nil {
		return textgenuc.Shadow{}, fmt.Errorf("prepare ACP one-shot directory: %w", err)
	}
	teardownCtx := context.WithoutCancel(ctx)
	profileName := string(req.Backend.Profile)
	var sess Session
	var runner *textGenRunner
	cleanup := func() {
		closeTextSession(teardownCtx, runner, sess, profileName, req.Backend.Bin, dir)
	}
	defer func() {
		if err != nil {
			cleanup()
		}
	}()

	snapshot := LaunchSnapshot{
		Profile:         req.Backend.Profile,
		Executable:      req.Backend.Bin,
		ExtraArgs:       slices.Clone(req.Backend.ExtraArgs),
		Env:             env,
		Model:           req.Model.OrEmpty(),
		Thinking:        req.Thinking.OrEmpty(),
		Mode:            "",
		Instructions:    req.SystemPrompt,
		ManagedAgent:    "",
		BackendSettings: slices.Clone(req.Backend.Settings),
		RoleSettings:    nil,
	}
	sess, err = prepareTextGenSession(reg.Profile, LaunchContext{
		Snapshot:  snapshot,
		SessionID: textGenSessionID,
		CWD:       dir,
	})
	if err != nil {
		return textgenuc.Shadow{}, err
	}

	args, err := sess.LaunchArgs()
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	label := reg.Label
	if label == "" {
		label = profileName
	}
	process, spawnErr := proc.StartProcess(
		ctx,
		label,
		protocolName,
		resolvedBin,
		dir,
		args,
		env,
		nil,
		proc.WithLaunchMarkerTeardown(),
	)
	if process == nil {
		return textgenuc.Shadow{}, spawnErr
	}

	runner = newTextGenRunner(process, reg.Profile, sess, snapshot, s.timeouts, s.clientVersion)

	if spawnErr != nil {
		return textgenuc.Shadow{}, runner.commandError(spawnErr)
	}
	appendTurn, err := runner.open(ctx, dir, req)
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	return textgenuc.Shadow{
		Append: appendTurn,
		Close:  cleanup,
	}, nil
}

// closeTextSession tears down partially or fully opened resources in reverse order.
func closeTextSession(teardownCtx context.Context, runner *textGenRunner, sess Session, profileName, bin, dir string) {
	if runner != nil {
		runner.close(teardownCtx)
	}
	if sess != nil {
		if closeErr := closeSession(sess); closeErr != nil {
			slog.WarnContext(
				teardownCtx,
				logTextGenCloseSessFailed,
				slog.String("profile", profileName),
				slog.String("executable", bin),
				slog.Any("error", closeErr),
			)
		}
	}
	if rmErr := os.RemoveAll(dir); rmErr != nil {
		slog.WarnContext(
			teardownCtx,
			logTextGenRemoveDirFailed,
			slog.String("profile", profileName),
			slog.String("dir", dir),
			slog.Any("error", rmErr),
		)
	}
}

// resolveTextGenBinary resolves and absolutizes the ACP executable before switching cwd to an empty temp dir.
func resolveTextGenBinary(bin string, env map[string]string) (string, error) {
	resolved, err := proc.LookPath(bin, env)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("resolve ACP one-shot executable: %w", err)
	}
	return abs, nil
}

// prepareTextGenSession prefers profile-specific one-shot isolation hooks over generic session preparation.
func prepareTextGenSession(profile Profile, launchCtx LaunchContext) (Session, error) {
	if tgp, ok := profile.(TextGenProfile); ok {
		return tgp.PrepareTextGen(launchCtx)
	}
	return profile.PrepareSession(launchCtx)
}

// textGenRunner owns the stdio JSON-RPC exchange for one isolated ACP subprocess.
type textGenRunner struct {
	process *proc.Process
	profile Profile
	session Session
	// snapshot holds the immutable launch configuration for profile metadata and instruction delivery checks.
	snapshot LaunchSnapshot
	// timeouts bounds handshake, session open/option RPCs, and cancellation writes.
	timeouts timeouts
	// clientVersion is reported to the ACP peer during initialize.
	clientVersion string
	// nextID allocates monotonic JSON-RPC request IDs.
	nextID int64
	// coalescer accumulates and filters assistant text updates for the turn.
	coalescer *updates.Coalescer
	// frames delivers decoded JSON-RPC stdout envelopes from the scanner goroutine.
	frames chan framing.Envelope
	// scanDone closes when the stdout scanner goroutine exits.
	scanDone chan struct{}
	// stopScan stops the stdout scanner goroutine during teardown.
	stopScan context.CancelFunc
	// scanErr records any stdout read failure before frames closes.
	scanErr error
}

// newTextGenRunner starts stdout scanning and configures the turn coalescer for one isolated ACP run.
func newTextGenRunner(
	process *proc.Process,
	profile Profile,
	sess Session,
	snapshot LaunchSnapshot,
	limits timeouts,
	clientVersion string,
) *textGenRunner {
	coalescer := updates.NewCoalescer(
		profile.NormalizeToolCall,
		profile.NormalizeToolResult,
		sess.NewBlockFilter,
	)
	coalescer.StreamChunks = true
	if filter, ok := sess.(StreamFilter); ok {
		coalescer.StreamPrefix = filter.StreamPrefix
	}
	scanCtx, stopScan := context.WithCancel(
		context.Background(),
	) //nolint:contextcheck // Detached scanner stopped explicitly in close().
	r := &textGenRunner{
		process:       process,
		profile:       profile,
		session:       sess,
		snapshot:      snapshot,
		timeouts:      limits,
		clientVersion: clientVersion,
		nextID:        0,
		coalescer:     coalescer,
		frames:        make(chan framing.Envelope),
		scanDone:      make(chan struct{}),
		stopScan:      stopScan,
		scanErr:       nil,
	}
	go r.scan(scanCtx)
	return r
}

// close terminates and reaps the subprocess group, logs any close failure, and waits for stdout scanning to finish.
func (r *textGenRunner) close(ctx context.Context) {
	r.stopScan()
	if err := r.process.Close(); err != nil {
		slog.WarnContext(
			ctx,
			logTextGenCloseProcFailed,
			slog.String("profile", string(r.snapshot.Profile)),
			slog.String("executable", r.snapshot.Executable),
			slog.Any("error", err),
		)
	}
	<-r.scanDone
}

// scan reads LF-delimited JSON-RPC 2.0 frames from stdout while tolerating non-JSON lines.
func (r *textGenRunner) scan(ctx context.Context) {
	defer close(r.scanDone)
	defer close(r.frames)
	for line, readErr := range common.StdoutLines(r.process.Output) {
		if readErr != nil {
			r.scanErr = readErr
			return
		}
		if len(line) == 0 {
			continue
		}
		var frame framing.Envelope
		if err := json.Unmarshal(line, &frame); err != nil ||
			(frame.Version != "" && frame.Version != framing.RPCVersion) {
			slog.DebugContext(ctx, "ignoring non-JSON-RPC ACP one-shot stdout line", slog.Int("bytes", len(line)))
			continue
		}
		select {
		case r.frames <- frame:
		case <-ctx.Done():
			return
		}
	}
}

// open configures the session once and returns a guarded turn sender.
func (r *textGenRunner) open(
	ctx context.Context,
	dir string,
	req textgenuc.Request,
) (func(context.Context, string) (string, error), error) {
	initCtx, cancelInit := context.WithTimeout(ctx, r.timeouts.Handshake)
	defer cancelInit()
	caps, err := handshake.Initialize(initCtx, r.call, r.clientVersion, handshake.HeadlessCapabilities())
	if err != nil {
		return nil, r.commandError(err)
	}

	sysPrompt, meta, nativePrompt := r.resolveSystemPrompt(caps, req.SystemPrompt)
	validator, hasValidator := r.session.(SessionValidator)
	if hasValidator {
		validator.BeforeOpenSession()
	}
	openCtx, cancelOpen := context.WithTimeout(ctx, r.timeouts.Session)
	defer cancelOpen()
	opened, err := handshake.OpenSession(openCtx, r.call, dir, sysPrompt, meta)
	if err != nil {
		return nil, r.commandError(err)
	}
	if hasValidator {
		if valErr := validator.ValidateOpenedSession(opened); valErr != nil {
			return nil, r.commandErrorWithDiagnostic(valErr, turnFailureDiagnostic(valErr, nil))
		}
	}

	optCtx, cancelOpt := context.WithTimeout(ctx, r.timeouts.Session)
	defer cancelOpt()
	if err = handshake.ApplyOptions(
		optCtx,
		r.call,
		opened.SessionID,
		opened.ConfigOptions,
		opened.HasConfigOptions,
		req.Model.OrEmpty(),
		req.Thinking.OrEmpty(),
		"",
		r.optionFallbacks(),
	); err != nil {
		return nil, r.commandError(err)
	}

	// Peers without native instructions receive them only in the seed turn.
	prefix := ""
	if !nativePrompt && req.SystemPrompt != "" {
		prefix = req.SystemPrompt + textGenPromptSeparator
	}
	return func(turnCtx context.Context, delta string) (string, error) {
		r.session.BeforeTurn()
		r.coalescer.Reset()
		prompt := prefix + delta
		prefix = ""
		return r.runPrompt(turnCtx, opened.SessionID, prompt)
	}, nil
}

// resolveSystemPrompt chooses profile _meta delivery, standard ACP systemPrompt, or prompt-prepend fallback.
func (r *textGenRunner) resolveSystemPrompt(
	caps handshake.AgentCapabilities, systemPrompt string,
) (appendPrompt *handshake.SystemPromptAppend, meta any, native bool) {
	meta = r.profile.SessionMeta(caps, r.snapshot, false)
	if r.profile.SupportsNativeInstructions(caps, r.snapshot) {
		return nil, meta, true
	}
	if caps.NativeSystemPrompt && systemPrompt != "" {
		return handshake.NewSystemPromptAppend(systemPrompt), meta, true
	}
	return nil, meta, false
}

// optionFallbacks returns optional profile-defined configOption fallback IDs keyed by ACP category.
func (r *textGenRunner) optionFallbacks() map[string][]string {
	if ofp, ok := r.profile.(OptionFallbackProfile); ok {
		return ofp.OptionFallbackIDs()
	}
	return nil
}

// allocID returns the next monotonic JSON-RPC request identifier.
func (r *textGenRunner) allocID() int64 {
	r.nextID++
	return r.nextID
}

// call writes one synchronous JSON-RPC request and waits for its correlated response while refusing side effects.
func (r *textGenRunner) call(ctx context.Context, method string, params any) (jsontext.Value, error) {
	id := r.allocID()
	if err := framing.WriteRequest(ctx, r.process.Input, id, method, params); err != nil {
		return nil, err
	}
	frame, err := r.waitResponse(ctx, id, false)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return nil, fmt.Errorf("ACP %s timed out: %w", method, ctx.Err())
		}
		return nil, err
	}
	return frame.Response(method)
}

// runPrompt dispatches one session/prompt, enforces side-effect refusal and output bounds, and classifies output.
func (r *textGenRunner) runPrompt(ctx context.Context, sessionID, promptText string) (string, error) {
	promptID := r.allocID()
	writeCtx, cancelWrite := context.WithTimeout(ctx, r.timeouts.Session)
	err := framing.WriteRequest(
		writeCtx,
		r.process.Input,
		promptID,
		framing.MethodSessionPrompt,
		submission.NewTextPromptParams(sessionID, promptText),
	)
	cancelWrite()
	if err != nil {
		return "", r.commandError(err)
	}
	frame, err := r.waitResponse(ctx, promptID, true)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			r.sendBestEffortCancel(sessionID)
			return "", r.commandError(fmt.Errorf("ACP one-shot prompt canceled: %w", ctx.Err()))
		}
		return "", r.commandError(err)
	}
	return r.finalizePrompt(frame)
}

// waitResponse reads frames until id responds while rejecting reverse requests and filtering notifications.
func (r *textGenRunner) waitResponse(ctx context.Context, id int64, collect bool) (framing.Envelope, error) {
	for {
		select {
		case <-ctx.Done():
			return framing.Envelope{}, ctx.Err()
		case frame, open := <-r.frames:
			if !open {
				return framing.Envelope{}, r.exitCause()
			}
			if frame.IsRequest() {
				return framing.Envelope{}, r.rejectRequest(ctx, frame)
			}
			if frame.IsNotification() {
				if err := r.handleNotification(frame, collect); err != nil {
					return framing.Envelope{}, err
				}
				continue
			}
			if frame.IsResponse() && framing.IDMatches(frame.ID, id) {
				return frame, nil
			}
		}
	}
}

// rejectRequest refuses any server-to-client RPC request and returns an abort error.
func (r *textGenRunner) rejectRequest(ctx context.Context, frame framing.Envelope) error {
	replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeouts.Cancel)
	defer cancel()
	_, replyErr := requests.Handle(replyCtx, replyCtx, r.process.Input, frame, nil)
	if replyErr == nil {
		// Give the peer a brief window to consume the refusal reply before tearing down its process group.
		r.drainBriefly()
	}
	var cause error
	if frame.Method == framing.MethodRequestPermission {
		cause = fmt.Errorf("ACP one-shot peer requested permission via %s", frame.Method)
	} else {
		cause = fmt.Errorf("ACP one-shot peer requested unsupported client RPC %q", frame.Method)
	}
	return errors.Join(cause, replyErr)
}

// handleNotification aborts on tool-call notifications and accumulates bounded assistant text during a prompt.
func (r *textGenRunner) handleNotification(frame framing.Envelope, collect bool) error {
	if frame.Method != framing.MethodSessionUpdate {
		return nil
	}
	kind := sessionUpdateKind(frame.Params)
	if kind == updates.KindToolCall || kind == updates.KindToolCallUpdate {
		return fmt.Errorf("ACP one-shot peer attempted disallowed tool activity (%s)", kind)
	}
	if !collect {
		return nil
	}
	if kind == updates.KindAgentThoughtChunk {
		// Discard unused reasoning deltas so long thinking streams never accumulate in memory.
		if r.coalescer.PeekOpenText() != "" {
			r.coalescer.Flush()
		}
		return nil
	}
	r.coalescer.Handle(frame.Params, true)
	if r.collectedBytes() > textGenOutputLimit {
		return fmt.Errorf("ACP one-shot output exceeded %d-byte limit", textGenOutputLimit)
	}
	return nil
}

// finalizePrompt flushes buffered text, classifies the turn before log cleanup, and enforces end_turn completion.
func (r *textGenRunner) finalizePrompt(frame framing.Envelope) (string, error) {
	r.coalescer.Flush()
	if r.collectedBytes() > textGenOutputLimit {
		return "", r.commandError(fmt.Errorf("ACP one-shot output exceeded %d-byte limit", textGenOutputLimit))
	}
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	stopReason := ""
	if rpcErr == nil {
		stopReason = submission.DecodeStopReason(raw)
	}
	outcome := r.session.ClassifyTurn(submission.TurnInput{
		StopReason:      stopReason,
		RPCError:        rpcErr,
		AccumulatedText: r.coalescer.AccumulatedText(),
		OpenText:        "",
	})
	if outcome.Failure != nil {
		return "", r.commandErrorWithDiagnostic(outcome.Failure, turnFailureDiagnostic(outcome.Failure, rpcErr))
	}
	if stopReason != submission.StopReasonEndTurn || outcome.Stopped {
		return "", r.commandErrorWithDiagnostic(
			fmt.Errorf("ACP one-shot prompt ended with stopReason %q", stopReason),
			stopReasonDiagnostic(stopReason),
		)
	}
	return strings.TrimSpace(outcome.Response), nil
}

// sendBestEffortCancel sends a bounded session/cancel notification when the caller cancels mid-turn.
func (r *textGenRunner) sendBestEffortCancel(sessionID string) {
	cancelCtx, cancel := context.WithTimeout(
		context.Background(),
		r.timeouts.Cancel,
	) //nolint:contextcheck // Best-effort cancel runs after caller ctx cancellation.
	defer cancel()
	if err := handshake.CancelNotification(cancelCtx, r.process.Input, sessionID); err == nil {
		r.drainBriefly()
	}
}

// drainBriefly waits up to a short bound for the peer to react to a cancel or refusal frame before SIGTERM.
func (r *textGenRunner) drainBriefly() {
	timer := time.NewTimer(min(r.timeouts.Cancel, textGenBriefDrainLimit))
	defer timer.Stop()
	select {
	case <-r.frames:
	case <-timer.C:
	}
}

// collectedBytes returns the total accumulated plus currently buffered assistant text bytes.
func (r *textGenRunner) collectedBytes() int {
	return len(r.coalescer.AccumulatedText()) + len(r.coalescer.PeekOpenText())
}

// exitCause collects the subprocess exit status or stdout read failure within a bounded drain window.
func (r *textGenRunner) exitCause() error {
	exitCtx, cancel := context.WithTimeout(
		context.Background(),
		textGenExitDrainLimit,
	) //nolint:contextcheck // Bounded exit drain after pipe EOF.
	defer cancel()
	return r.process.ExitCause(exitCtx, r.scanErr)
}

// commandError wraps a one-shot failure together with any extracted RPC diagnostic and subprocess stderr.
func (r *textGenRunner) commandError(cause error) error {
	diagnostic := ""
	if rpcErr, ok := errors.AsType[framing.RPCError](cause); ok {
		diagnostic = cleanRPCMessage(rpcErr)
	}
	return r.commandErrorWithDiagnostic(cause, diagnostic)
}

// commandErrorWithDiagnostic wraps a one-shot failure with an explicit user-facing diagnostic and stderr.
func (r *textGenRunner) commandErrorWithDiagnostic(cause error, diagnostic string) error {
	return &domaintextgen.CommandError{
		Cause:      cause,
		Diagnostic: strings.TrimSpace(diagnostic),
		Stderr:     strings.TrimSpace(r.process.Stderr()),
	}
}

// stopReasonDiagnostic translates an unexpected ACP turn termination into a plain human-readable reason.
func stopReasonDiagnostic(stopReason string) string {
	switch stopReason {
	case textGenStopReasonMaxTokens:
		return textGenDiagMaxTokens
	case submission.StopReasonCancelled:
		return textGenDiagCancelled
	default:
		return textGenDiagStopped
	}
}

// turnFailureDiagnostic extracts the user-facing provider message from a classified turn failure.
func turnFailureDiagnostic(failure, rpcErr error) string {
	if extracted, ok := errors.AsType[framing.RPCError](failure); ok {
		return cleanRPCMessage(extracted)
	}
	msg := strings.TrimSpace(failure.Error())
	if rpcErr != nil {
		if extracted, ok := errors.AsType[framing.RPCError](rpcErr); ok {
			if clean := cleanRPCMessage(extracted); clean != "" {
				msg = strings.Replace(msg, rpcErr.Error(), clean, 1)
			}
		}
	}
	return msg
}

// cleanRPCMessage formats a JSON-RPC peer error without Subfleet's internal method or code wrapper.
func cleanRPCMessage(rpcErr framing.RPCError) string {
	msg := strings.TrimSpace(rpcErr.Message)
	if len(rpcErr.Data) != 0 && rpcErr.Data.Kind() != jsontext.KindNull {
		data := strings.TrimSpace(string(rpcErr.Data))
		if data != "" {
			if msg == "" {
				return data
			}
			return msg + "\n" + data
		}
	}
	return msg
}

// sessionUpdateKind extracts the sessionUpdate discriminator from a session/update notification payload.
func sessionUpdateKind(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var env textGenUpdateEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	return env.Update.SessionUpdate
}
