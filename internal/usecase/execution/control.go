package execution

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/branch"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// commandKind identifies an owner command accepted by the actor.
type commandKind uint8

const (
	startCommand           commandKind = iota // startCommand submits the first prompt of a new conversation.
	sendCommand                               // sendCommand submits a follow-up.
	stopCommand                               // stopCommand releases a conversation.
	lifecycleStopCommand                      // lifecycleStopCommand releases resources even for faulted idle actors.
	checkoutReleaseCommand                    // checkoutReleaseCommand releases an inactive delegated resource only.
)

// command holds one invocation and a reply that never blocks the actor.
type command struct {
	stoppedBy  string                  // Attribution recorded when stopCommand ends a turn.
	call       mcp.SessionCall         // Initiating MCP call metadata for send admissions.
	assignment mo.Option[workflow.Run] // Workflow run attached to an initial start command.
	kind       commandKind             // Operation requested from the actor.
	prompt     string                  // Prompt text for start or send commands.
	reply      chan commandResult      // Buffered result channel delivered once by the actor.
}

// commandResult reports a committed acknowledgment or stop outcome.
type commandResult struct {
	outcome execution.Outcome // Terminal outcome returned for stop commands.
	err     error             // Command failure or acknowledgment error.
}

// newCommand constructs a command that can complete after its caller disconnects.
func newCommand(kind commandKind, prompt string) command {
	return command{
		assignment: mo.None[workflow.Run](),
		stoppedBy:  branch.Parent,
		call:       mcp.SessionCall{},
		kind:       kind,
		prompt:     prompt,
		reply:      make(chan commandResult, 1),
	}
}

// wait observes command completion without tying admitted backend work to the request context.
func (c command) wait(ctx context.Context) (execution.Outcome, error) {
	select {
	case result := <-c.reply:
		return result.outcome, result.err
	case <-ctx.Done():
		// An admitted command can finish after its caller stops waiting.
		switch c.kind {
		case startCommand:
			return "", delegation.StartOutcomeUnknown.WithCause(ctx.Err())
		case stopCommand, lifecycleStopCommand, checkoutReleaseCommand:
			return "", delegation.StopOutcomeUnknown.WithCause(ctx.Err())
		case sendCommand:
			return "", delegation.SendDeliveryUnknown.WithCause(ctx.Err())
		}
		return "", ctx.Err()
	}
}

// isStop reports whether the command may overtake unadmitted sends.
func (c command) isStop() bool {
	return c.kind == stopCommand || c.kind == lifecycleStopCommand
}

// isRelease reports whether the command may be resolved without acquiring a new actor.
func (c command) isRelease() bool { return c.isStop() || c.kind == checkoutReleaseCommand }

// shouldConsumeStopOutcome restricts stop-time delivery to outcomes reported to the parent.
func shouldConsumeStopOutcome(stoppedBy string, outcome execution.Outcome) bool {
	return stoppedBy == branch.Parent && (outcome == execution.Stopped || outcome == execution.Failed)
}

// consumeStopOutcome records the delivery of an already-settled outcome.
func (s *Service) consumeStopOutcome(ctx context.Context, current delegation.View) error {
	if current.Delivered {
		return nil
	}
	attempt, ok := current.ResultAttempt.Get()
	if !ok {
		return fmt.Errorf("session %q has a stop outcome without an owning attempt", current.LocalID)
	}
	return s.repo.ConsumeDelivery(ctx, current.ID, attempt, time.Now())
}

// finishColdStop returns the saved result without acquiring a backend.
func (s *Service) finishColdStop(ctx context.Context, cmd command, view delegation.View) (execution.Outcome, error) {
	current := view.Current()
	outcome, ok := current.Outcome.Get()
	if !ok && cmd.kind != checkoutReleaseCommand {
		return "", fmt.Errorf("session %q has no owned handle", view.LocalID)
	}
	if cmd.kind == stopCommand && shouldConsumeStopOutcome(cmd.stoppedBy, outcome) {
		if err := s.consumeStopOutcome(ctx, current); err != nil {
			return "", err
		}
	}
	return outcome, nil
}

// Send acknowledges a follow-up only after the backend accepts it durably.
func (s *Service) Send(ctx context.Context, call mcp.SessionCall, localID, message string) error {
	cmd := newCommand(sendCommand, message)
	cmd.call = call
	_, err := s.control(ctx, call.Owner, localID, cmd)
	return err
}

// Stop releases owned work and returns its preserved or newly settled outcome.
func (s *Service) Stop(ctx context.Context, owner, localID string) (execution.Outcome, error) {
	return s.control(ctx, owner, localID, newCommand(stopCommand, ""))
}

// control resolves an owner-local ID before handing work to the global actor registry.
func (s *Service) control(
	ctx context.Context,
	owner string,
	localID string,
	cmd command,
) (execution.Outcome, error) {
	if strings.TrimSpace(localID) == "" {
		const blankID = "session_id must not be blank"
		return "", delegation.BlankSessionID.WithDiagnostic(blankID)
	}
	if cmd.kind == sendCommand && strings.TrimSpace(cmd.prompt) == "" {
		const blankMessage = "message must not be blank"
		return "", delegation.BlankMessage.WithDiagnostic(blankMessage)
	}
	for {
		observed := s.registrySnapshot()
		views, readErr := s.views.ReadSessions(ctx, owner, localID)
		if readErr != nil {
			return "", readErr
		}
		if len(views) == 0 {
			return "", delegation.UnknownOwnedSession(localID)
		}
		wait, cold, enqueueErr := s.enqueue(ctx, observed, views[0], cmd)
		if enqueueErr != nil {
			return "", enqueueErr
		}
		if view, ok := cold.Get(); ok {
			return s.finishColdStop(ctx, cmd, view)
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

// enqueue serializes handoff with registration and eviction under the registry lock.
func (s *Service) enqueue(
	ctx context.Context,
	observed <-chan struct{},
	view delegation.View,
	cmd command,
) (wait mo.Option[<-chan struct{}], cold mo.Option[delegation.View], err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return mo.None[<-chan struct{}](), mo.None[delegation.View](), errClosing
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return mo.None[<-chan struct{}](), mo.None[delegation.View](), cancelErr
	}
	a := s.resident[view.ID]
	if a == nil {
		if observed != s.registryChanged {
			// A prior actor may have committed between the read and its eviction.
			return mo.Some(observed), mo.None[delegation.View](), nil
		}
		if view.Status == execution.Starting && len(s.inFlight) != 0 {
			// The reservation can become readable just before Start installs its actor.
			return mo.Some[<-chan struct{}](s.registryChanged), mo.None[delegation.View](), nil
		}
		if cmd.isRelease() && !view.HasRuntime {
			return mo.None[<-chan struct{}](), mo.Some(view), nil
		}
		a = newActor(s, view)
		s.resident[view.ID] = a
		s.actors.Add(1)
		loadCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		a.cancelLoad = cancel
		go a.loadCold(loadCtx)
	} else if cmd.isStop() && a.cancelLoad != nil && !a.view.HasRuntime {
		// No command can have been admitted yet. Fence this read before allowing
		// another actor to acquire the same conversation.
		a.cancelLoad()
		delete(s.resident, view.ID)
		s.signalRegistryLocked()
		return mo.None[<-chan struct{}](), mo.Some(a.view), nil
	}
	a.pending = append(a.pending, cmd)
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return mo.None[<-chan struct{}](), mo.None[delegation.View](), nil
}

// loadCold restores the saved launch after the actor owns its command mailbox.
func (a *actor) loadCold(ctx context.Context) {
	saved, runtime, err := a.manager.repo.ReadLaunch(ctx, a.view.ID)
	a.manager.mu.Lock()
	if err == nil {
		err = ctx.Err()
	}
	a.cancelLoad()
	a.cancelLoad = nil
	if err == nil {
		a.manager.mu.Unlock()
		a.saved, a.runtime = saved, runtime
		a.adapter = a.manager.drivers[saved.Prepared.Driver]
		a.run(context.WithoutCancel(ctx))
		return
	}
	defer close(a.done)
	if a.manager.resident[a.view.ID] == a {
		delete(a.manager.resident, a.view.ID)
		a.manager.signalRegistryLocked()
	}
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

// nextCommand lets Stop overtake unadmitted sends without letting them restart
// the conversation after release. Later commands remain ordered after Stop.
func (a *actor) nextCommand() (command, bool) {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if a.deleted || len(a.pending) == 0 {
		return command{}, false
	}
	for i := range a.pending {
		if !a.pending[i].isStop() {
			continue
		}
		pending := a.pending[i]
		for j := range a.pending[:i] {
			skipped := &a.pending[j]
			if skipped.kind == startCommand {
				// Reservation is already durable: settle it before replying.
				a.startReply = skipped.reply
			} else {
				skipped.reply <- commandResult{
					outcome: "",
					err:     context.Canceled,
				}
			}
		}
		clear(a.pending[:i+1])
		a.pending = a.pending[i+1:]
		return pending, true
	}
	if a.busy {
		return command{}, false
	}
	cmd := a.pending[0]
	a.pending[0] = command{}
	a.pending = a.pending[1:]
	return cmd, true
}

// evict removes an idle actor only when no commands or faults remain pending.
func (a *actor) evict(shutdown bool) bool {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if !shutdown && !a.deleted &&
		(len(a.pending) != 0 || a.startReply != nil || a.storageFault() != nil) {
		return false
	}
	for i := range a.pending {
		a.pending[i].reply <- commandResult{
			outcome: "",
			err:     errClosing,
		}
	}
	if a.deleted {
		a.replyStart(errClosing)
	}
	delete(a.manager.resident, a.view.ID)
	a.manager.signalRegistryLocked()
	return true
}
