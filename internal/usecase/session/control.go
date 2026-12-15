package session

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// commandKind identifies an owner command accepted by the actor.
type commandKind uint8

const (
	startCommand commandKind = iota // startCommand submits the first prompt of a new conversation.
	sendCommand                     // sendCommand submits a follow-up.
	stopCommand                     // stopCommand releases a conversation.
)

// command holds one invocation and a reply that never blocks the actor.
type command struct {
	assignment mo.Option[workflow.Run]
	kind       commandKind
	prompt     string
	reply      chan commandResult
}

// commandResult reports a committed acknowledgment or stop outcome.
type commandResult struct {
	outcome state.Outcome
	err     error
}

// newCommand constructs a command that can complete after its caller disconnects.
func newCommand(kind commandKind, prompt string) command {
	return command{
		assignment: mo.None[workflow.Run](),
		kind:       kind,
		prompt:     prompt,
		reply:      make(chan commandResult, 1),
	}
}

// wait observes command completion without tying admitted backend work to the request context.
func (c command) wait(ctx context.Context) (state.Outcome, error) {
	select {
	case result := <-c.reply:
		return result.outcome, result.err
	case <-ctx.Done():
		// An admitted command can finish after its caller stops waiting.
		switch c.kind {
		case startCommand:
			return "", mcp.StartOutcomeUnknown.WithCause(ctx.Err())
		case stopCommand:
			return "", mcp.StopOutcomeUnknown.WithCause(ctx.Err())
		case sendCommand:
			return "", mcp.SendDeliveryUnknown.WithCause(ctx.Err())
		}
		return "", ctx.Err()
	}
}

// Send acknowledges a follow-up only after the backend accepts it durably.
func (s *Service) Send(ctx context.Context, owner, localID, message string) error {
	_, err := s.control(ctx, owner, localID, newCommand(sendCommand, message))
	return err
}

// Stop releases owned work and returns its preserved or newly settled outcome.
func (s *Service) Stop(ctx context.Context, owner, localID string) (state.Outcome, error) {
	return s.control(ctx, owner, localID, newCommand(stopCommand, ""))
}

// control resolves an owner-local ID before handing work to the global actor registry.
func (s *Service) control(
	ctx context.Context,
	owner string,
	localID string,
	cmd command,
) (state.Outcome, error) {
	if strings.TrimSpace(localID) == "" {
		const blankID = "session_id must not be blank"
		return "", mcp.BlankSessionID.WithDiagnostic(blankID)
	}
	if cmd.kind == sendCommand && strings.TrimSpace(cmd.prompt) == "" {
		const blankMessage = "message must not be blank"
		return "", mcp.BlankMessage.WithDiagnostic(blankMessage)
	}
	for {
		observed := s.SubscribeChanges()
		views, readErr := s.repo.ReadSessions(ctx, owner, localID)
		if readErr != nil {
			return "", readErr
		}
		if len(views) == 0 {
			return "", unknownSession(localID)
		}
		wait, enqueueErr := s.enqueue(ctx, observed, views[0], cmd)
		if enqueueErr != nil {
			return "", enqueueErr
		}
		wake, retry := wait.Get()
		if !retry {
			return cmd.wait(ctx)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-s.shutdown:
			return "", errClosing
		case <-wake:
		}
	}
}

// unknownSession does not distinguish an absent ID from an ID owned by someone else.
func unknownSession(id string) error {
	return mcp.UnknownSession.WithCause(fmt.Errorf("unknown owned session %q", id))
}

// enqueue serializes handoff with registration and eviction under the registry lock.
func (s *Service) enqueue(
	ctx context.Context,
	observed <-chan struct{},
	view state.View,
	cmd command,
) (mo.Option[<-chan struct{}], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return mo.None[<-chan struct{}](), errClosing
	}
	if err := ctx.Err(); err != nil {
		return mo.None[<-chan struct{}](), err
	}
	a := s.resident[view.ID]
	if a == nil {
		if observed != s.wake {
			// A prior actor may have committed between the read and its eviction.
			return mo.Some(observed), nil
		}
		if view.Status == state.Starting && s.reserving != 0 {
			// The reservation can become readable just before Start installs its actor.
			return mo.Some[<-chan struct{}](s.wake), nil
		}
		if cmd.kind == stopCommand && !view.HasRuntime {
			return mo.None[<-chan struct{}](), cmd.finishColdStop(view)
		}
		a = newActor(s, view)
		s.resident[view.ID] = a
		s.actors.Add(1)
		go a.loadCold(context.WithoutCancel(ctx))
	}
	a.pending = append(a.pending, cmd)
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return mo.None[<-chan struct{}](), nil
}

// finishColdStop returns the saved result without acquiring a backend.
func (c command) finishColdStop(view state.View) error {
	outcome, ok := view.Outcome.Get()
	if !ok {
		return fmt.Errorf("session %q has no owned handle", view.LocalID)
	}
	c.reply <- commandResult{
		outcome: outcome,
		err:     nil,
	}
	return nil
}

// loadCold restores the saved launch after the actor owns its command mailbox.
func (a *actor) loadCold(ctx context.Context) {
	saved, runtime, err := a.manager.repo.ReadLaunch(ctx, a.view.ID)
	if err == nil {
		a.saved, a.runtime = saved, runtime
		a.adapter = a.manager.drivers[saved.Prepared.Driver]
		a.run(ctx)
		return
	}
	a.manager.mu.Lock()
	delete(a.manager.resident, a.view.ID)
	pending := a.pending
	a.manager.mu.Unlock()
	for i := range pending {
		pending[i].reply <- commandResult{
			outcome: "",
			err:     fmt.Errorf("load owned session: %w", err),
		}
	}
	a.manager.actors.Done()
}

// nextCommand takes the oldest command; a stop at the head can cancel an in-flight submission.
func (a *actor) nextCommand() (command, bool) {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if len(a.pending) == 0 {
		return command{}, false
	}
	cmd := a.pending[0]
	if a.busy {
		if cmd.kind == stopCommand && a.cancelSubmit != nil && !a.accepted {
			a.stopCanceled = true
			a.cancelSubmit()
		}
		return command{}, false
	}
	a.pending[0] = command{}
	a.pending = a.pending[1:]
	return cmd, true
}

// evict retires an unused actor only if no command arrived during cleanup.
// evict removes an idle actor only when no commands, workflow events, or faults remain pending.
func (a *actor) evict(shutdown bool) bool {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if !shutdown &&
		(len(a.pending) != 0 || len(a.workflowEvents) != 0 || a.manager.faults[a.view.ID].Failure.IsSome()) {
		return false
	}
	for i := range a.pending {
		a.pending[i].reply <- commandResult{
			outcome: "",
			err:     errClosing,
		}
	}
	for i := range a.workflowEvents {
		close(a.workflowEvents[i].done)
	}
	a.workflowEvents = nil
	delete(a.manager.resident, a.view.ID)
	return true
}

// nextWorkflowEvent pops the oldest queued workflow event for this actor.
func (a *actor) nextWorkflowEvent() (workflowEventRequest, bool) {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if len(a.workflowEvents) == 0 {
		return workflowEventRequest{}, false
	}
	req := a.workflowEvents[0]
	a.workflowEvents[0] = workflowEventRequest{}
	a.workflowEvents = a.workflowEvents[1:]
	return req, true
}

// drainWorkflowEvents commits all queued workflow events in order without interfering with active turns.
func (a *actor) drainWorkflowEvents(ctx context.Context) {
	for {
		req, ok := a.nextWorkflowEvent()
		if !ok {
			return
		}
		update := a.update(state.WorkflowEvent)
		update.Workflow = mo.Some(req.event)
		if !req.event.CreatedAt.IsZero() {
			update.At = req.event.CreatedAt
		}
		if err := a.commit(ctx, update); err != nil {
			slog.WarnContext(ctx, "commit workflow event in session actor", "session_id", a.view.ID, "error", err)
		}
		close(req.done)
	}
}
