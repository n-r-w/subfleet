package bridge

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// cancelMethod notifies the daemon that a host has abandoned an RPC.
const cancelMethod = "notifications/cancelled" //nolint:misspell // MCP defines this spelling.

// pendingCalls keeps exact JSON-RPC IDs until forwarding has finished or the host has disconnected.
type pendingCalls struct {
	mu  sync.Mutex
	ids map[jsonrpc.ID]struct{}
}

// sessionState coordinates the active upstream MCP HTTP session and single-flight recovery.
type sessionState struct {
	mu                 sync.Mutex
	state              session
	initRequest        *jsonrpc.Request
	initializedRequest *jsonrpc.Request
	streamCancel       context.CancelCauseFunc
	recovering         *recoveryFlight
}

// recoveryFlight shares one upstream session reinitialization among concurrent callers.
type recoveryFlight struct {
	done  chan struct{}
	state session
	err   error
}

// current returns a snapshot of the active upstream session metadata.
func (s *sessionState) current() session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// set records the latest handshake result and retains a successful initialize request for recovery.
func (s *sessionState) set(state session, initReq *jsonrpc.Request) {
	s.mu.Lock()
	s.state = state
	if initReq != nil {
		s.initRequest = initReq
	}
	s.mu.Unlock()
}

// setInitialized retains the host's notifications/initialized frame for upstream session recovery.
func (s *sessionState) setInitialized(req *jsonrpc.Request) {
	s.mu.Lock()
	s.initializedRequest = req
	s.mu.Unlock()
}

// setStreamCancel replaces the active GET stream canceler and cancels any prior stream.
func (s *sessionState) setStreamCancel(cancel context.CancelCauseFunc) {
	s.mu.Lock()
	prev := s.streamCancel
	s.streamCancel = cancel
	s.mu.Unlock()
	if prev != nil {
		prev(context.Canceled)
	}
}

// track records a host call before its HTTP request can start.
func (p *pendingCalls) track(request *jsonrpc.Request) {
	if request != nil && request.IsCall() {
		p.mu.Lock()
		p.ids[request.ID] = struct{}{}
		p.mu.Unlock()
	}
}

// finish removes a host call after ordinary forwarding completes.
func (p *pendingCalls) finish(request *jsonrpc.Request) {
	if request != nil && request.IsCall() {
		p.mu.Lock()
		delete(p.ids, request.ID)
		p.mu.Unlock()
	}
}

// cancelOutstanding attempts all abandoned RPC cancellations within one phase before DELETE.
func (p proxy) cancelOutstanding(ctx context.Context, state session, ids map[jsonrpc.ID]struct{}) error {
	if state.id == "" || len(ids) == 0 {
		return nil
	}
	limit, cancel := context.WithTimeout(ctx, p.controlBudget)
	defer cancel()
	var notifications sync.WaitGroup
	failures := make(chan error, len(ids))
	for id := range ids {
		notifications.Go(func() {
			if err := p.cancelCall(limit, state, id); err != nil {
				failures <- err
			}
		})
	}
	notifications.Wait()
	close(failures)
	var causes []error
	for err := range failures {
		causes = append(causes, err)
	}
	return errors.Join(causes...)
}

// cancelCall posts a protocol cancellation without sending a tool call or rewriting the ID.
func (p proxy) cancelCall(ctx context.Context, state session, id jsonrpc.ID) error {
	params, err := jsonv2.Marshal(mcp.CancelledParams{Meta: nil, Reason: "", RequestID: id.Raw()})
	if err != nil {
		return fmt.Errorf("encode abandoned MCP request ID: %w", err)
	}
	notification := &jsonrpc.Request{ID: jsonrpc.ID{}, Method: cancelMethod, Params: params, Extra: nil}
	_, _, err = p.upstream.post(ctx, state, notification, p.writer(ctx))
	return err
}

// admit acknowledges the handshake and gets event stream headers before calls can proceed.
func (p proxy) admit(ctx context.Context, request *jsonrpc.Request, workers *sync.WaitGroup) error {
	p.session.setInitialized(request)
	state := p.session.current()
	streamCancel, err := p.admitSession(ctx, state, request, workers)
	if err == nil {
		p.session.setStreamCancel(streamCancel)
		return nil
	}
	if errors.Is(err, errUnknownSession) && state.id != "" {
		_, err = p.recover(ctx, state.id, workers)
	}
	return err
}

// admitSession sends notifications/initialized and establishes the optional GET stream for one session.
func (p proxy) admitSession(
	ctx context.Context, state session, request *jsonrpc.Request, workers *sync.WaitGroup,
) (context.CancelCauseFunc, error) {
	limit, cancel := context.WithTimeout(ctx, p.controlBudget)
	_, _, err := p.upstream.post(limit, state, request, p.writer(ctx))
	cancel()
	if err != nil {
		return nil, err
	}
	return p.startStream(ctx, state, workers)
}

// recover replaces a confirmed unknown upstream session once across concurrent callers.
func (p proxy) recover(ctx context.Context, failedID string, workers *sync.WaitGroup) (session, error) {
	if failedID == "" {
		return session{}, errors.New("cannot recover without a negotiated MCP session ID")
	}
	s := p.session
	s.mu.Lock()
	if s.state.id != failedID {
		current := s.state
		s.mu.Unlock()
		return current, nil
	}
	if flight := s.recovering; flight != nil {
		s.mu.Unlock()
		select {
		case <-flight.done:
			return flight.state, flight.err
		case <-ctx.Done():
			return session{}, ctx.Err()
		}
	}
	initReq := s.initRequest
	initializedReq := s.initializedRequest
	if initReq == nil {
		s.mu.Unlock()
		return session{}, errors.New("cannot recover MCP session without retained initialize request")
	}
	flight := &recoveryFlight{
		done:  make(chan struct{}),
		state: session{},
		err:   nil,
	}
	s.recovering = flight
	s.mu.Unlock()

	newState, streamCancel, err := p.reinitialize(ctx, initReq, initializedReq, workers)

	s.mu.Lock()
	var prevCancel context.CancelCauseFunc
	if err == nil {
		prevCancel = s.streamCancel
		s.state = newState
		s.streamCancel = streamCancel
	}
	flight.state = newState
	flight.err = err
	s.recovering = nil
	close(flight.done)
	s.mu.Unlock()
	if prevCancel != nil {
		prevCancel(context.Canceled)
	}

	return newState, err
}

// reinitialize negotiates a replacement upstream session and replays admission if previously sent.
func (p proxy) reinitialize(
	ctx context.Context, initReq, initializedReq *jsonrpc.Request, workers *sync.WaitGroup,
) (session, context.CancelCauseFunc, error) {
	response, state, err := p.negotiateSession(ctx, initReq)
	if err != nil {
		if state.id != "" {
			_ = p.release(ctx, state)
		}
		return session{}, nil, err
	}
	if response.Error != nil {
		if state.id != "" {
			_ = p.release(ctx, state)
		}
		return session{}, nil, fmt.Errorf("reinitialize MCP session: %w", response.Error)
	}
	if initializedReq == nil {
		return state, nil, nil
	}
	streamCancel, err := p.admitSession(ctx, state, initializedReq, workers)
	if err != nil {
		_ = p.release(ctx, state)
		return session{}, nil, err
	}
	return state, streamCancel, nil
}

// startStream bounds establishment without attaching a deadline to the admitted stream.
func (p proxy) startStream(
	ctx context.Context, state session, workers *sync.WaitGroup,
) (context.CancelCauseFunc, error) {
	streamCtx, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(p.controlBudget, func() { cancel(context.DeadlineExceeded) })
	body, err := p.upstream.openStream(streamCtx, state)
	if !timer.Stop() && err == nil {
		if body != nil {
			_ = body.Close()
		}
		err = fmt.Errorf("establish MCP GET stream: %w", context.DeadlineExceeded)
	}
	if err != nil || body == nil {
		cancel(nil)
		return nil, err
	}
	workers.Go(func() {
		defer cancel(nil)
		p.listen(streamCtx, body)
	})
	return cancel, nil
}

// listen relays server messages until the admitted GET ends or the host disconnects.
func (p proxy) listen(ctx context.Context, body io.ReadCloser) {
	defer func() { _ = body.Close() }()
	for msg, err := range streamMessages(body) {
		if err != nil {
			logTransportFailure(ctx, fmt.Errorf("read MCP GET stream: %w", err))
			return
		}
		if writeErr := p.write(ctx, msg); writeErr != nil {
			return
		}
	}
}
