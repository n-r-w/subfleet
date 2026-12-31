// Package session owns Codex JSON-RPC request/response transport, handshake, and thread acquisition.
package session

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// DenyApproval keeps native execution non-interactive.
const DenyApproval = "never"

// Transport owns correlated JSON-RPC request/response framing over the Codex app-server pipes.
type Transport struct {
	// Process owns the running Codex app-server subprocess and stdio pipes.
	Process *proc.Process
	// Frames delivers decoded inbound JSON-RPC envelopes in wire order.
	Frames <-chan framing.Envelope
	// ReadScanErr returns any terminal stdout read error after Frames closes.
	ReadScanErr func() error
	// AnswerRequest builds the reply payload for a server-initiated JSON-RPC request.
	AnswerRequest func(method string) map[string]any
	// OnLoss records a terminal transport or process failure observed during Receive.
	OnLoss  func(error)
	OnUsage func(context.Context, executionuc.DriverEvent) error // Context usage observation sink including stop drain.
	// OnRateLimits observes account/rateLimits/updated notifications when configured without interrupting turns.
	OnRateLimits        func(context.Context, jsontext.Value)
	usageThread         string                            // Bound native thread ID for usage observation.
	usageEpoch          uint64                            // Handle generation epoch attached to emitted usage events.
	pendingUsage        map[string]execution.ContextUsage // Latest pre-bind context snapshot per candidate thread.
	pendingSessionUsage map[string]execution.SessionUsage // Latest pre-bind cumulative snapshot per candidate thread.
	// nextID allocates monotonically increasing JSON-RPC request identifiers.
	nextID uint64
	// controls stores the thread-scoped capabilities and readback state.
	controls sessionControls
	// toolPolicies retains non-approve per-tool overrides discovered from config/read.
	toolPolicies map[string]toolPolicy
}

// nextRequest builds the exact envelope for the next serial transport call.
func (t *Transport) nextRequest(method string, params any) map[string]any {
	return map[string]any{
		framing.RPCVersionKey: framing.RPCVersion,
		"id":                  t.nextID + 1,
		framing.RPCMethodKey:  method,
		"params":              params,
	}
}

// Call sends one native request and consumes frames in wire order until its matching response.
func (t *Transport) Call(
	ctx context.Context, method string, params any, observe func(framing.Envelope) error,
) (jsontext.Value, error) {
	request := t.nextRequest(method, params)
	t.nextID++
	id := t.nextID
	if err := t.writeFrame(ctx, method, request, observe); err != nil {
		return nil, err
	}
	idText := strconv.FormatUint(id, 10)
	for {
		frame, err := t.Receive(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("await Codex %s response: %w", method, err)
		}
		if frame.Method == "" && string(frame.ID) == idText {
			return frame.Response(method)
		}
		if dispatchErr := t.Dispatch(ctx, frame, observe); dispatchErr != nil {
			return nil, dispatchErr
		}
	}
}

// writeFrame keeps final stdout evidence and the write cause together after a broken command pipe.
func (t *Transport) writeFrame(
	ctx context.Context, method string, record any, observe func(framing.Envelope) error,
) error {
	ctx, cancel := context.WithTimeout(ctx, framing.RPCTimeout)
	defer cancel()
	cause := t.write(ctx, method, record)
	if !errors.Is(cause, syscall.EPIPE) {
		return cause
	}
	for {
		frame, err := t.Receive(ctx, cause)
		if err != nil {
			return err
		}
		if frame.Method != "" && len(frame.ID) == 0 {
			if observeErr := t.Dispatch(ctx, frame, observe); observeErr != nil {
				return errors.Join(cause, observeErr)
			}
		}
	}
}

// write sends a JSON line on the command pipe within the operation's context.
func (t *Transport) write(ctx context.Context, method string, record any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode Codex %s: %w", method, err)
	}
	pipe := t.Process.Input
	until, _ := ctx.Deadline()
	if deadlineErr := pipe.SetWriteDeadline(until); deadlineErr != nil {
		return fmt.Errorf("set Codex %s write deadline: %w", method, deadlineErr)
	}
	done := make(chan struct{})
	cancelWrite := context.AfterFunc(ctx, func() {
		_ = pipe.SetWriteDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !cancelWrite() {
			<-done
		}
	}()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if _, writeErr := pipe.Write(append(data, '\n')); writeErr != nil {
		return fmt.Errorf("write Codex %s: %w", method, errors.Join(writeErr, ctx.Err()))
	}
	return nil
}

// Receive drains a frame or reports EOF with the underlying process or pipe diagnosis.
func (t *Transport) Receive(ctx context.Context, writeFault error) (framing.Envelope, error) {
	select {
	case frame, open := <-t.Frames:
		if open {
			return frame, nil
		}
		var scanErr error
		if t.ReadScanErr != nil {
			scanErr = t.ReadScanErr()
		}
		loss := errors.Join(t.Process.ExitCause(ctx, scanErr), writeFault)
		if t.OnLoss != nil {
			t.OnLoss(loss)
		}
		return framing.Envelope{}, loss
	case <-ctx.Done():
		return framing.Envelope{}, errors.Join(ctx.Err(), writeFault)
	}
}

// Dispatch handles native requests and forwards only notifications to the observation owner.
func (t *Transport) Dispatch(
	ctx context.Context, frame framing.Envelope, observe func(framing.Envelope) error,
) error {
	if frame.Method == "" {
		return nil
	}
	if len(frame.ID) == 0 {
		if frame.Method == usageUpdated && t.OnUsage != nil {
			return t.observeUsage(ctx, frame.Params)
		}
		if frame.Method == framing.RateLimitsUpdated && t.OnRateLimits != nil {
			t.OnRateLimits(ctx, frame.Params)
			return nil
		}
		if frame.Method == settingsUpdated && t.controls.thread != "" {
			return t.observeSettings(ctx, frame)
		}
		return observe(frame)
	}
	if kind := frame.ID.Kind(); kind == jsontext.KindNumber || kind == jsontext.KindString {
		reply := t.AnswerRequest(frame.Method)
		reply[framing.RPCVersionKey], reply["id"] = framing.RPCVersion, frame.ID
		return t.writeFrame(ctx, frame.Method, reply, observe)
	}
	return nil
}

// cwdKey names the working directory field in Codex RPC requests.
const cwdKey = "cwd"

// Initialize performs the Codex app-server handshake without starting or resuming a thread.
func Initialize(ctx context.Context, t *Transport, clientVersion string) error {
	const clientName, clientTitle = "subfleet", "Subfleet"
	params := map[string]any{
		"clientInfo":   map[string]string{"name": clientName, "title": clientTitle, "version": clientVersion},
		"capabilities": map[string]bool{"experimentalApi": true},
	}
	if _, err := t.Call(ctx, framing.Initialize, params, ignoreNotification); err != nil {
		return err
	}
	notice := map[string]string{
		framing.RPCVersionKey: framing.RPCVersion,
		framing.RPCMethodKey:  framing.Initialized,
	}
	return t.writeFrame(ctx, framing.Initialized, notice, ignoreNotification)
}

// Acquire negotiates stdio and verifies the new or resumed native thread.
func Acquire(
	ctx context.Context,
	t *Transport,
	plan launch.Plan,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
	saved string,
	clientVersion string,
) (string, error) {
	if err := Initialize(ctx, t, clientVersion); err != nil {
		return "", err
	}
	bridge, managed := plan.Bridge.Get()
	if managed {
		if err := t.checkConfig(ctx, req.PhysicalCWD, bridge.Entry); err != nil {
			return "", err
		}
	}
	method, params, hasLaunchOverride := buildAcquireRequest(plan, req, saved)
	prepare := executionuc.NewBarrierEvent(executionuc.PrepareEffect, req.Epoch).ForAttempt(req.AttemptID)
	if err := prepare.Publish(ctx, events); err != nil {
		return "", err
	}
	raw, err := callAcquireThread(ctx, t, method, params, hasLaunchOverride)
	if err != nil {
		return "", err
	}
	id, err := threadIdentity(raw, method, saved)
	if err != nil {
		return "", err
	}
	if managed {
		return id, t.qualify(ctx, id, raw, req, plan, hasLaunchOverride, events)
	}
	if saved == "" {
		bound := executionuc.NewBackendBoundEvent(req.Epoch, id).ForAttempt(req.AttemptID)
		if bindErr := bound.Publish(ctx, events); bindErr != nil {
			return "", bindErr
		}
	}
	if bindErr := t.BindUsage(ctx, id, req.Epoch); bindErr != nil {
		return "", bindErr
	}
	return id, nil
}

// buildAcquireRequest constructs the thread/start or thread/resume method and parameters.
func buildAcquireRequest(
	plan launch.Plan,
	req executionuc.LaunchRequest,
	saved string,
) (method string, params map[string]any, hasLaunchOverride bool) {
	method = framing.ThreadStart
	params = map[string]any{
		cwdKey:           req.PhysicalCWD,
		"approvalPolicy": DenyApproval,
		"sandbox":        plan.Mode,
	}
	bridge, managed := plan.Bridge.Get()
	targetModel, targetEffort := plan.Model, plan.Effort
	if managed && saved == "" {
		if override, ok := plan.LaunchOverride.Get(); ok {
			targetModel = override.Model
			targetEffort = override.Thinking
			hasLaunchOverride = true
		}
	}
	if managed {
		cfg := map[string]any{launch.ServerKey: bridge.Entry}
		if targetEffort != "" {
			cfg[launch.EffortKey] = targetEffort
		}
		params["config"] = cfg
	}
	if targetModel != "" {
		params["model"] = targetModel
	}
	if plan.Instructions != "" {
		params["developerInstructions"] = plan.Instructions
	}
	if saved != "" {
		method = framing.ThreadResume
		params[framing.NativeThreadKey], params["excludeTurns"] = saved, true
	}
	return method, params, hasLaunchOverride
}

// callAcquireThread runs thread/start or thread/resume and retries once without stale launch overrides.
func callAcquireThread(
	ctx context.Context,
	t *Transport,
	method string,
	params map[string]any,
	hasLaunchOverride bool,
) (jsontext.Value, error) {
	raw, err := t.Call(ctx, method, params, ignoreNotification)
	if err != nil && hasLaunchOverride && isSelectionRejectionRPCError(err) {
		// Retry once without the stale launch override so the healthy session opens and reports live capabilities.
		delete(params, "model")
		if cfg, ok := params["config"].(map[string]any); ok {
			delete(cfg, launch.EffortKey)
		}
		return t.Call(ctx, method, params, ignoreNotification)
	}
	return raw, err
}

// threadIdentity extracts and validates the thread ID from a thread/start or thread/resume result.
func threadIdentity(raw jsontext.Value, method, saved string) (string, error) {
	var reply struct {
		Thread framing.NativeIdentity `json:"thread"`
	}
	if decodeErr := json.Unmarshal(raw, &reply); decodeErr != nil {
		return "", fmt.Errorf("decode Codex %s result %s: %w", method, raw, decodeErr)
	}
	id := reply.Thread.ID
	if strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("invalid Codex %s result without thread identity: %s", method, raw)
	}
	if saved != "" && id != saved {
		return "", fmt.Errorf("invalid Codex %s thread %q, expected saved thread %q", method, id, saved)
	}
	return id, nil
}
