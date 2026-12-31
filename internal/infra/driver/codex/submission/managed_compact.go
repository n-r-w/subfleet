package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Compact rewrites the loaded thread's context without submitting input.
func (s *State) Compact(handleCtx, ctx context.Context) error {
	if *s.Thread == "" || s.Callbacks.ActiveTurnID() != "" || *s.Uncertain != nil || *s.Loss != nil {
		return uc.RefusalError{Cause: uc.ErrStaleHandle}
	}
	if err := handleCtx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopClose := context.AfterFunc(handleCtx, cancel)
	defer stopClose()

	emit := s.Transport.OnUsage
	usage, err := s.compactThread(ctx)
	if err != nil {
		return err
	}
	if emit != nil {
		return emit(ctx, uc.NewContextUsageEvent(s.Request.Epoch, usage))
	}
	return nil
}

// compactThread scopes usage and turn observations to this operation until the native outcome is known.
func (s *State) compactThread(ctx context.Context) (mo.Option[execution.ContextUsage], error) {
	emit := s.Transport.OnUsage
	defer func() { s.Transport.OnUsage = emit }()
	var usage mo.Option[execution.ContextUsage]
	s.Transport.OnUsage = func(usageCtx context.Context, event uc.DriverEvent) error {
		if event.Kind == uc.SessionUsageUpdated {
			if emit != nil {
				return emit(usageCtx, event)
			}
			return nil
		}
		if snapshot, ok := event.ContextUsage.Get(); ok && snapshot.Valid() {
			usage = event.ContextUsage
		}
		return nil
	}

	turn := compactionTurn{
		thread:     *s.Thread,
		id:         "",
		terminal:   mo.None[framing.NativeTurn](),
		diagnostic: "",
	}
	observe := func(frame framing.Envelope) error {
		turn.observe(frame, s.Seen)
		return nil
	}
	// Only acceptance is an RPC deadline; the summarizer runs until its turn completes or the caller cancels.
	start, cancel := context.WithTimeout(ctx, framing.RPCTimeout)
	params := map[string]string{framing.NativeThreadKey: turn.thread}
	_, err := s.Transport.Call(start, framing.ThreadCompactStart, params, observe)
	cancel()
	if _, refused := errors.AsType[framing.RPCError](err); refused {
		return mo.None[execution.ContextUsage](), uc.RefusalError{Cause: err}
	}
	if err == nil {
		err = s.awaitCompaction(ctx, &turn, observe)
	}
	if err == nil {
		return usage, nil
	}
	if _, refused := errors.AsType[uc.RefusalError](err); !refused && ctx.Err() == nil && *s.Loss == nil {
		*s.Loss = err
	}
	return mo.None[execution.ContextUsage](), err
}

// awaitCompaction keeps processing server requests while awaiting the identified terminal notification.
func (s *State) awaitCompaction(ctx context.Context, turn *compactionTurn, observe func(framing.Envelope) error) error {
	for turn.terminal.IsNone() && ctx.Err() == nil {
		frame, err := s.Transport.Receive(ctx, nil)
		if err != nil {
			return err
		}
		if dispatchErr := s.Transport.Dispatch(ctx, frame, observe); dispatchErr != nil {
			return dispatchErr
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return turn.outcome()
}

// compactionTurn attributes native notifications without entering ordinary turn settlement.
type compactionTurn struct {
	thread     string                        // Bound native conversation.
	id         string                        // Native identity established by a start or context-compaction item.
	terminal   mo.Option[framing.NativeTurn] // Authoritative terminal from the identified turn.
	diagnostic string                        // Last non-retrying error from the identified turn.
}

// observe ignores other threads, already seen turns, and non-compaction observations.
func (c *compactionTurn) observe(frame framing.Envelope, seen map[string]struct{}) {
	if c.terminal.IsSome() {
		return
	}
	switch frame.Method {
	case framing.TurnStarted, framing.ItemStarted, framing.ItemCompleted, framing.TurnCompleted, framing.TurnDiagnostic:
	default:
		return
	}
	n, ok := framing.DecodeNotification(frame.Params)
	if !ok || n.ThreadID != c.thread {
		return
	}
	if c.id == "" {
		c.identify(compactionIdentity(frame.Method, n), seen)
		return
	}
	switch {
	case frame.Method == framing.TurnDiagnostic && n.TurnID == c.id && !n.WillRetry:
		c.diagnostic = n.Error.Text()
	case frame.Method == framing.TurnCompleted && n.Turn.ID == c.id:
		c.terminal = mo.Some(n.Turn)
	}
}

// compactionIdentity extracts a new native turn identity from a lifecycle start or compaction item.
func compactionIdentity(method string, n framing.Notification) string {
	switch method {
	case framing.TurnStarted:
		return n.Turn.ID
	case framing.ItemStarted, framing.ItemCompleted:
		const contextCompaction = "contextCompaction"
		var item struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(n.Item, &item) == nil && item.Type == contextCompaction {
			return n.TurnID
		}
	}
	return ""
}

// identify binds the first eligible native turn and prevents reuse by later submissions.
func (c *compactionTurn) identify(id string, seen map[string]struct{}) {
	if _, reused := seen[id]; !reused && id != "" && c.id == "" {
		c.id = id
		seen[id] = struct{}{}
	}
}

// outcome distinguishes a confirmed native refusal from an indeterminate protocol result.
func (c *compactionTurn) outcome() error {
	turn := c.terminal.OrEmpty()
	switch turn.Status {
	case framing.TurnStatusCompleted:
		return nil
	case framing.TurnStatusFailed, framing.TurnStatusInterrupted:
		diagnostic := turn.Error.Text()
		if diagnostic == "" {
			diagnostic = c.diagnostic
		}
		if diagnostic == "" {
			diagnostic = "Codex context compaction " + turn.Status
		}
		return uc.RefusalError{Cause: errors.New(diagnostic)}
	default:
		return fmt.Errorf("unexpected Codex compaction turn status %q", turn.Status)
	}
}
