package bridge

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/samber/mo"
)

// pendingCalls keeps exact comparable CallIDs until forwarding has finished or the host has disconnected.
type pendingCalls struct {
	// mu guards ids.
	mu sync.Mutex
	// ids tracks in-flight call identifiers awaiting completion.
	ids map[CallID]struct{}
}

// sessionState coordinates the active upstream MCP HTTP session and single-flight recovery.
type sessionState struct {
	// mu guards all fields below.
	mu sync.Mutex
	// state holds the active upstream session ID and protocol version.
	state Session
	// initRequest retains the successful initialize frame for session recovery.
	initRequest mo.Option[Frame]
	// initializedRequest retains the notifications/initialized frame for recovery replay.
	initializedRequest mo.Option[Frame]
	// streamCancel cancels the active upstream GET SSE stream if one is open.
	streamCancel context.CancelCauseFunc
	// recovering points to the in-flight recovery shared by concurrent callers.
	recovering *recoveryFlight
}

// recoveryFlight shares one upstream session reinitialization among concurrent callers.
type recoveryFlight struct {
	// done is closed when the recovery attempt finishes.
	done chan struct{}
	// state holds the replacement session on success.
	state Session
	// err holds the recovery failure, if any.
	err error
}

// current returns a snapshot of the active upstream session metadata.
func (s *sessionState) current() Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// set records the latest handshake result and retains a successful initialize request for recovery.
func (s *sessionState) set(state Session, initReq mo.Option[Frame]) {
	s.mu.Lock()
	s.state = state
	if initReq.IsPresent() {
		s.initRequest = initReq
	}
	s.mu.Unlock()
}

// setInitialized retains the host's notifications/initialized frame for upstream session recovery.
func (s *sessionState) setInitialized(frame Frame) {
	s.mu.Lock()
	s.initializedRequest = mo.Some(frame)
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
func (p *pendingCalls) track(frame Frame) {
	if frame.Kind == FrameCall && frame.ID.IsSet {
		p.mu.Lock()
		p.ids[frame.ID] = struct{}{}
		p.mu.Unlock()
	}
}

// finish removes a host call after ordinary forwarding completes.
func (p *pendingCalls) finish(frame Frame) {
	if frame.Kind == FrameCall && frame.ID.IsSet {
		p.mu.Lock()
		delete(p.ids, frame.ID)
		p.mu.Unlock()
	}
}

// snapshot returns a copy of all currently tracked call IDs.
func (p *pendingCalls) snapshot() map[CallID]struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[CallID]struct{}, len(p.ids))
	maps.Copy(out, p.ids)
	return out
}

// cancelOutstanding attempts all abandoned RPC cancellations within one phase before DELETE.
func (s *Service) cancelOutstanding(
	ctx context.Context,
	state Session,
	ids map[CallID]struct{},
) error {
	if state.ID == "" || len(ids) == 0 {
		return nil
	}
	limit, cancel := context.WithTimeout(ctx, s.controlBudget)
	defer cancel()
	var notifications sync.WaitGroup
	failures := make(chan error, len(ids))
	for id := range ids {
		notifications.Go(func() {
			if err := s.upstream.CancelCall(limit, state, id); err != nil {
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

// admit acknowledges the handshake and gets event stream headers before calls can proceed.
func (s *Service) admit(
	ctx context.Context,
	frame Frame,
	emit func(context.Context, Frame) error,
) error {
	s.session.setInitialized(frame)
	state := s.session.current()
	streamCancel, err := s.admitSession(ctx, state, frame, emit)
	if err == nil {
		s.session.setStreamCancel(streamCancel)
		return nil
	}
	if errors.Is(err, ErrUnknownSession) && state.ID != "" {
		_, err = s.recover(ctx, state.ID, emit)
	}
	return err
}

// admitSession sends notifications/initialized and establishes the optional GET stream for one session.
func (s *Service) admitSession(
	ctx context.Context,
	state Session,
	frame Frame,
	emit func(context.Context, Frame) error,
) (context.CancelCauseFunc, error) {
	limit, cancel := context.WithTimeout(ctx, s.controlBudget)
	_, err := s.upstream.Post(limit, state, frame, emit)
	cancel()
	if err != nil {
		return nil, err
	}
	return s.startStream(ctx, state, emit)
}

// recover replaces a confirmed unknown upstream session once across concurrent callers.
func (s *Service) recover(
	ctx context.Context,
	failedID string,
	emit func(context.Context, Frame) error,
) (Session, error) {
	if failedID == "" {
		return Session{}, errors.New("cannot recover without a negotiated MCP session ID")
	}
	st := s.session
	st.mu.Lock()
	if st.state.ID != failedID {
		current := st.state
		st.mu.Unlock()
		return current, nil
	}
	if flight := st.recovering; flight != nil {
		st.mu.Unlock()
		select {
		case <-flight.done:
			return flight.state, flight.err
		case <-ctx.Done():
			return Session{}, ctx.Err()
		}
	}
	initReq, hasInit := st.initRequest.Get()
	initializedReq := st.initializedRequest
	if !hasInit {
		st.mu.Unlock()
		return Session{}, errors.New("cannot recover MCP session without retained initialize request")
	}
	flight := &recoveryFlight{
		done:  make(chan struct{}),
		state: Session{},
		err:   nil,
	}
	st.recovering = flight
	st.mu.Unlock()

	newState, streamCancel, err := s.reinitialize(ctx, initReq, initializedReq, emit)

	st.mu.Lock()
	var prevCancel context.CancelCauseFunc
	if err == nil {
		prevCancel = st.streamCancel
		st.state = newState
		st.streamCancel = streamCancel
	}
	flight.state = newState
	flight.err = err
	st.recovering = nil
	close(flight.done)
	st.mu.Unlock()
	if prevCancel != nil {
		prevCancel(context.Canceled)
	}

	return newState, err
}

// reinitialize negotiates a replacement upstream session and replays admission if previously sent.
func (s *Service) reinitialize(
	ctx context.Context,
	initReq Frame,
	initializedReq mo.Option[Frame],
	emit func(context.Context, Frame) error,
) (Session, context.CancelCauseFunc, error) {
	res, state, err := s.negotiateSession(ctx, initReq, emit)
	if err != nil {
		if state.ID != "" {
			_ = s.release(ctx, state)
		}
		return Session{}, nil, err
	}
	if rpc, ok := res.RPCError.Get(); ok {
		if state.ID != "" {
			_ = s.release(ctx, state)
		}
		return Session{}, nil, fmt.Errorf("reinitialize MCP session: JSON-RPC error %d: %s", rpc.Code, rpc.Message)
	}
	initAck, hasAck := initializedReq.Get()
	if !hasAck {
		return state, nil, nil
	}
	streamCancel, err := s.admitSession(ctx, state, initAck, emit)
	if err != nil {
		_ = s.release(ctx, state)
		return Session{}, nil, err
	}
	return state, streamCancel, nil
}

// startStream bounds establishment without attaching a deadline to the admitted stream.
func (s *Service) startStream(
	ctx context.Context,
	state Session,
	emit func(context.Context, Frame) error,
) (context.CancelCauseFunc, error) {
	streamCtx, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(s.controlBudget, func() { cancel(context.DeadlineExceeded) })
	stream, err := s.upstream.OpenStream(streamCtx, state)
	if !timer.Stop() && err == nil {
		if stream != nil {
			_ = stream.Close()
		}
		err = fmt.Errorf("establish MCP GET stream: %w", context.DeadlineExceeded)
	}
	if err != nil || stream == nil {
		cancel(nil)
		return nil, err
	}
	s.workers.Go(func() {
		defer cancel(nil)
		s.listen(streamCtx, stream, emit)
	})
	return cancel, nil
}

// listen relays server messages until the admitted GET ends or the host disconnects.
func (s *Service) listen(
	ctx context.Context,
	stream Stream,
	emit func(context.Context, Frame) error,
) {
	defer func() { _ = stream.Close() }()
	for {
		frame, ok, err := stream.Next()
		if err != nil {
			logTransportFailure(ctx, fmt.Errorf("read MCP GET stream: %w", err))
			return
		}
		if !ok {
			return
		}
		if emitErr := emit(ctx, frame); emitErr != nil {
			return
		}
	}
}
