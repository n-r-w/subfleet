// Package submission owns Codex turn submission, steering, sandbox policy mapping, and interruption.
package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TurnCallbacks binds turn-observer state mutations without coupling submission to settlement.
type TurnCallbacks struct {
	// StartTurn begins observing a newly accepted unmanaged native turn.
	StartTurn func(id string)
	// StartManagedTurn begins observing a newly accepted managed turn bound to attempt.
	StartManagedTurn func(id string, attempt int64)
	// ActiveTurnID returns the currently active native turn ID, if any.
	ActiveTurnID func() string
	// MarkPartitioned marks that a steer crossed the active turn.
	MarkPartitioned func()
	// MarkTerminalOnly suppresses progress output while draining for turn/completed.
	MarkTerminalOnly func()
	// AdvanceSegment moves observation attribution to the next steered prompt segment.
	AdvanceSegment func()
	// ClearTurn resets active turn observation state.
	ClearTurn func()
	// Observe forwards a frame to the turn observer.
	Observe func(ctx context.Context, frame framing.Envelope) error
}

// State holds the submission-owned correlation and steering state for one Codex protocol loop.
type State struct {
	// Guidance tracks an in-flight managed steer awaiting its echoed user item.
	Guidance Guidance
	// Transport sends correlated JSON-RPC requests and reads responses.
	Transport *codexsession.Transport
	// Plan carries the immutable launch snapshot used to build turn parameters.
	Plan launch.Snapshot
	// Request holds the launch identity and epoch bound to this session.
	Request executionuc.LaunchRequest
	// Events is the outbound driver event stream owned by the caller.
	Events chan<- executionuc.DriverEvent
	// Thread points to the protocol loop's acquired native thread ID.
	Thread *string
	// Seen records accepted native turn IDs to reject duplicate turn identities.
	Seen map[string]struct{}
	// Uncertain points to the protocol loop's ambiguous-submission fence error.
	Uncertain *error
	// Loss points to the protocol loop's terminal transport or process failure.
	Loss *error
	// Drained points to the event slice collected during an explicit interrupt.
	Drained *[]executionuc.DriverEvent
	// Acquire starts or resumes the native thread when not yet bound.
	Acquire func(ctx context.Context, saved string) error
	// Callbacks invokes turn-observer state transitions owned by settlement.
	Callbacks TurnCallbacks
}

// earlyNotifications retains a bounded window until the reply identifies its owner.
type earlyNotifications struct {
	// frames holds buffered notification envelopes in arrival order.
	frames []framing.Envelope
	// bytes tracks cumulative Params byte size.
	bytes int
}

// collect holds only turn observations that might be attributed after acknowledgment.
func (p *earlyNotifications) collect(frame framing.Envelope) error {
	switch frame.Method {
	case framing.ItemStarted, framing.ItemCompleted, framing.TurnCompleted, framing.TurnDiagnostic:
	default:
		return nil
	}
	return p.appendFrame(frame)
}

// collectManaged buffers streaming assistant and reasoning deltas in addition to standard turn notifications.
func (p *earlyNotifications) collectManaged(frame framing.Envelope) error {
	switch frame.Method {
	case framing.AgentDelta, framing.ReasoningSummaryDelta, framing.ReasoningTextDelta:
		return p.appendFrame(frame)
	}
	return p.collect(frame)
}

// appendFrame adds frame to the early buffer while enforcing count and byte limits.
func (p *earlyNotifications) appendFrame(frame framing.Envelope) error {
	const (
		maxEarlyCount             = 4096
		maxEarlyNotificationBytes = 16 << 20
	)
	p.bytes += len(frame.Params)
	if p.bytes > maxEarlyNotificationBytes || len(p.frames) == maxEarlyCount {
		return errors.New("too much Codex turn output before input acknowledgment")
	}
	p.frames = append(p.frames, frame)
	return nil
}

// ended reports whether pending already observed turn/completed for thread and turn id.
func (p *earlyNotifications) ended(thread, id string) bool {
	for i := range p.frames {
		frame := &p.frames[i]
		if frame.Method == framing.TurnCompleted {
			if n, ok := framing.DecodeNotification(frame.Params); ok && n.ThreadID == thread && n.Turn.ID == id {
				return true
			}
		}
	}
	return false
}

// Submit commits acceptance before attributing early and subsequent notifications to the new input.
func (s *State) Submit(handleCtx, ctx context.Context, input executionuc.Input) error {
	if *s.Thread == "" {
		if err := s.Acquire(ctx, s.Request.BackendID); err != nil {
			return err
		}
	}
	prompt, barrier := input.Message(false)
	prior := s.Callbacks.ActiveTurnID()
	delivery := userDelivery{
		AttemptID: input.AttemptID,
		ClientID:  "",
		Content:   inputParts(prompt, nil),
	}
	if prior != "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return fmt.Errorf("allocate Codex steer client identity: %w", err)
		}
		delivery.ClientID = id.String()
	}
	method, params := s.turnRequest(delivery, prior)
	if err := s.publishBarrier(ctx, input.AttemptID, barrier); err != nil {
		return err
	}
	var early earlyNotifications
	raw, err := s.Transport.Call(ctx, method, params, early.collect)
	if err != nil {
		return s.rejectRPC(handleCtx, ctx, err, early, delivery)
	}
	id, err := acceptedID(s.Seen, method, prior, raw)
	if err != nil {
		return s.rejectRPC(handleCtx, ctx, err, early, delivery)
	}
	if prior != "" {
		return s.finishSteer(handleCtx, ctx, delivery, early)
	}
	if commitErr := s.publishBarrier(handleCtx, input.AttemptID, executionuc.TurnAccepted); commitErr != nil {
		*s.Uncertain = commitErr
		return commitErr
	}
	s.Callbacks.StartTurn(id)
	s.Seen[id] = struct{}{}
	return s.flush(handleCtx, early.frames)
}

// Interrupt waits for the targeted terminal even when the interrupt request is refused.
func (s *State) Interrupt(ctx context.Context) error {
	if *s.Uncertain != nil {
		return *s.Uncertain
	}
	activeID := s.Callbacks.ActiveTurnID()
	if activeID == "" {
		return nil
	}
	params := map[string]string{framing.NativeThreadKey: *s.Thread, "turnId": activeID}
	observe := func(frame framing.Envelope) error { return s.Callbacks.Observe(ctx, frame) }
	_, requestErr := s.Transport.Call(ctx, framing.TurnInterrupt, params, observe)
	refusal, refused := errors.AsType[framing.RPCError](requestErr)
	if requestErr != nil && !refused {
		return requestErr
	}
	if err := s.drainInterrupt(ctx, observe); err != nil {
		return errors.Join(requestErr, err)
	}
	if refused && isInactiveInterrupt(refusal) && s.noteNaturalSettlement(requestErr) {
		return nil
	}
	return requestErr
}

// drainInterrupt observes terminal events within the existing explicit-stop deadline.
func (s *State) drainInterrupt(ctx context.Context, observe func(framing.Envelope) error) error {
	for s.Callbacks.ActiveTurnID() != "" {
		frame, err := s.Transport.Receive(ctx, nil)
		if err != nil {
			return fmt.Errorf("drain Codex %s: %w", framing.TurnInterrupt, err)
		}
		if dispatchErr := s.Transport.Dispatch(ctx, frame, observe); dispatchErr != nil {
			return dispatchErr
		}
	}
	return nil
}

// isInactiveInterrupt recognizes the release-defined refusal when there is no active target.
func isInactiveInterrupt(e framing.RPCError) bool {
	const invalidRequest = -32600
	const noActiveTurn = "no active turn to interrupt"
	return *e.Code == invalidRequest && e.Message == noActiveTurn
}

// noteNaturalSettlement keeps the covered refusal in history without turning a natural result into a stop error.
func (s *State) noteNaturalSettlement(refusal error) bool {
	drained := *s.Drained
	for i := range drained {
		event := &drained[i]
		if event.Kind == executionuc.TurnSettled && !event.Result.OrEmpty().Stopped {
			event.Cause = refusal
			return true
		}
	}
	return false
}

// publishBarrier waits for the actor to persist a protocol boundary.
func (s *State) publishBarrier(ctx context.Context, attemptID int64, kind executionuc.DriverEventKind) error {
	return executionuc.NewBarrierEvent(kind, s.Request.Epoch).ForAttempt(attemptID).Publish(ctx, s.Events)
}

// turnRequest steers only a known active turn and otherwise starts a new native turn.
func (s *State) turnRequest(delivery userDelivery, prior string) (method string, params map[string]any) {
	params = map[string]any{
		framing.NativeThreadKey: *s.Thread,
		"input":                 delivery.Content,
	}
	if prior != "" {
		params["expectedTurnId"], params["clientUserMessageId"] = prior, delivery.ClientID
		return framing.TurnSteer, params
	}
	params["cwd"], params["approvalPolicy"] = s.Request.PhysicalCWD, codexsession.DenyApproval
	params["sandboxPolicy"] = sandboxPolicy(s.Plan.Mode)
	if s.Plan.Model != "" {
		params["model"] = s.Plan.Model
	}
	if s.Plan.Effort != "" {
		params["effort"] = s.Plan.Effort
	}
	return framing.TurnStart, params
}

// sandboxPolicy translates an already validated role mode to the native turn schema.
func sandboxPolicy(mode string) map[string]any {
	const (
		networkAccess        = "networkAccess"
		readOnlyPolicy       = "readOnly"
		fullAccessPolicy     = "dangerFullAccess"
		workspaceWritePolicy = "workspaceWrite"
	)
	switch mode {
	case launch.ReadOnly:
		return map[string]any{framing.NativeTypeKey: readOnlyPolicy, networkAccess: false}
	case launch.FullAccess:
		return map[string]any{framing.NativeTypeKey: fullAccessPolicy}
	default:
		return map[string]any{
			framing.NativeTypeKey: workspaceWritePolicy, "writableRoots": []string{}, networkAccess: false,
			"excludeTmpdirEnvVar": false, "excludeSlashTmp": false,
		}
	}
}

// acceptedID rejects a mismatched steer and never aliases a new turn to an earlier one.
func acceptedID(seen map[string]struct{}, method, prior string, raw jsontext.Value) (string, error) {
	var reply struct {
		Turn   framing.NativeIdentity `json:"turn"`
		TurnID string                 `json:"turnId"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", fmt.Errorf("decode Codex %s acknowledgment %s: %w", method, raw, err)
	}
	if method == framing.TurnSteer {
		if reply.TurnID == prior {
			return prior, nil
		}
		return "", fmt.Errorf("invalid Codex %s turn %q, expected active turn %q", method, reply.TurnID, prior)
	}
	id := reply.Turn.ID
	_, used := seen[id]
	if strings.TrimSpace(id) == "" || used {
		return "", fmt.Errorf("invalid Codex %s result with empty or already observed turn identity: %s", method, raw)
	}
	return id, nil
}

// reject orders a definite refusal before prior progress and fences observation after uncertain delivery.
func (s *State) reject(
	ctx context.Context, attemptID int64, cause error, refused bool, early earlyNotifications,
) error {
	if refused {
		cause = executionuc.RefusalError{Cause: cause}
	} else {
		s.Callbacks.ClearTurn()
		*s.Uncertain = cause
	}
	if *s.Loss != nil || ctx.Err() != nil {
		return cause
	}
	event := executionuc.NewBarrierEvent(executionuc.SubmissionRejected, s.Request.Epoch).ForAttempt(attemptID)
	event.Cause = cause
	if err := event.Publish(ctx, s.Events); err != nil {
		return errors.Join(cause, err)
	}
	if refused {
		return errors.Join(cause, s.flush(ctx, early.frames))
	}
	return cause
}

// flush applies buffered observations in wire order against the decided turn identity.
func (s *State) flush(ctx context.Context, frames []framing.Envelope) error {
	for i := range frames {
		if err := s.Callbacks.Observe(ctx, frames[i]); err != nil {
			return err
		}
	}
	return nil
}

// userDelivery identifies the actual user item, not just the native turn accepting it.
type userDelivery struct {
	// AttemptID is the local attempt owning this submitted user message.
	AttemptID int64
	// ClientID is the unique clientUserMessageId sent with the turn request.
	ClientID string
	// Content holds the encoded text and image parts matched against the echoed user item.
	Content []inputPart
}

// matches detects the live user item that Codex records before sampling with the new input.
func (d userDelivery) matches(frame framing.Envelope, thread, turn string) bool {
	if d.ClientID == "" || turn == "" || len(frame.ID) != 0 ||
		(frame.Method != framing.ItemStarted && frame.Method != framing.ItemCompleted) {
		return false
	}
	n, ok := framing.DecodeNotification(frame.Params)
	if !ok || n.ThreadID != thread || n.TurnID != turn {
		return false
	}
	const userMessage = "userMessage"
	var user struct {
		Type     string      `json:"type"`
		ID       string      `json:"id"`
		ClientID string      `json:"clientId"`
		Content  []inputPart `json:"content"`
	}
	return json.Unmarshal(n.Item, &user) == nil && user.Type == userMessage && user.ID != "" &&
		user.ClientID == d.ClientID && slices.EqualFunc(user.Content, d.Content, func(a, b inputPart) bool {
		return a.Type == b.Type && a.Text == b.Text && a.URL == b.URL
	})
}

// finishSteer keeps the previous prompt current until the user-item boundary agrees with the ACK.
func (s *State) finishSteer(handleCtx, ctx context.Context, delivery userDelivery, early earlyNotifications) error {
	// A native terminal snapshot cannot date any message relative to this steer.
	s.Callbacks.MarkPartitioned()
	err := s.awaitDelivery(handleCtx, ctx, delivery, early.frames)
	if err == nil {
		return nil
	}
	if *s.Loss == nil && (errors.Is(err, context.Canceled) || errors.Is(err, executionuc.ErrStaleHandle)) {
		// Stop canceled the candidate, not the verified native turn. Drain only its terminal evidence.
		s.Callbacks.MarkTerminalOnly()
		return err
	}
	return s.reject(ctx, delivery.AttemptID, err, false, earlyNotifications{})
}

// awaitDelivery processes both pre-ACK frames and the live stream in the same order.
func (s *State) awaitDelivery(handleCtx, ctx context.Context, delivery userDelivery, early []framing.Envelope) error {
	observe := func(frame framing.Envelope) error { return s.Callbacks.Observe(handleCtx, frame) }
	for i := range early {
		if delivery.matches(early[i], *s.Thread, s.Callbacks.ActiveTurnID()) {
			return s.transferPrompt(handleCtx, delivery.AttemptID, early[i+1:])
		}
		if err := observe(early[i]); err != nil {
			return err
		}
	}
	for s.Callbacks.ActiveTurnID() != "" {
		frame, err := s.Transport.Receive(ctx, nil)
		if err != nil {
			return fmt.Errorf("await Codex steer delivery: %w", err)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			// A terminal frame already read must survive cancellation of the delivery wait.
			s.Callbacks.MarkTerminalOnly()
			return errors.Join(ctx.Err(), observe(frame))
		}
		if delivery.matches(frame, *s.Thread, s.Callbacks.ActiveTurnID()) {
			return s.transferPrompt(handleCtx, delivery.AttemptID, nil)
		}
		if dispatchErr := s.Transport.Dispatch(ctx, frame, observe); dispatchErr != nil {
			return dispatchErr
		}
	}
	return errors.New("native Codex turn ended without confirming steer delivery")
}

// transferPrompt gives the next local prompt only observations at or after the proven delivery boundary.
func (s *State) transferPrompt(ctx context.Context, attemptID int64, following []framing.Envelope) error {
	if err := s.publishBarrier(ctx, attemptID, executionuc.TurnAccepted); err != nil {
		return err
	}
	s.Callbacks.AdvanceSegment()
	return s.flush(ctx, following)
}

// correlatedRefusal excludes internal errors: Codex may already have queued the client message.
func correlatedRefusal(err error) bool {
	const internalError = -32603
	rpc, ok := errors.AsType[framing.RPCError](err)
	return ok && *rpc.Code != internalError
}

// rejectRPC keeps the prior observations and treats contradictory delivery evidence as uncertain.
func (s *State) rejectRPC(
	handleCtx, ctx context.Context, cause error, early earlyNotifications, delivery userDelivery,
) error {
	if delivery.ClientID == "" {
		_, refused := errors.AsType[framing.RPCError](cause)
		return s.reject(ctx, delivery.AttemptID, cause, refused, early)
	}
	refused := correlatedRefusal(cause)
	prefix, crossed := s.priorFrames(early.frames, delivery)
	if refused && !crossed {
		return s.reject(ctx, delivery.AttemptID, cause, true, early)
	}
	if refused {
		cause = fmt.Errorf("contradictory Codex steer refusal after reporting the submitted user item: %w", cause)
	}
	// The whole-turn snapshot cannot establish which side of an unconfirmed steer produced its text.
	s.Callbacks.MarkPartitioned()
	cause = errors.Join(cause, s.flush(handleCtx, prefix))
	return s.reject(ctx, delivery.AttemptID, cause, false, earlyNotifications{})
}

// priorFrames excludes the delivery boundary itself and all records after it.
func (s *State) priorFrames(
	frames []framing.Envelope, delivery userDelivery,
) (prefix []framing.Envelope, crossed bool) {
	activeID := s.Callbacks.ActiveTurnID()
	for i := range frames {
		if delivery.matches(frames[i], *s.Thread, activeID) {
			return frames[:i], true
		}
	}
	return frames, false
}
