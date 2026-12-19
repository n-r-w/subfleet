package bridge

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/samber/mo"

	ctrlbridge "github.com/n-r-w/subfleet/internal/controller/bridge"
)

const (
	// initializeMethod negotiates a session and protocol with the daemon.
	initializeMethod = "initialize"

	// initializedMethod acknowledges the negotiated session before normal calls begin.
	initializedMethod = "notifications/initialized"

	// controlTimeout bounds each session control phase when no positive budget is supplied.
	controlTimeout = 5 * time.Second

	// diagnostic identifies operator-side forwarding failures.
	diagnostic = "subfleet MCP bridge transport failure"
)

// Service orchestrates a single stdio MCP bridge session against an upstream daemon.
type Service struct {
	upstream Upstream
	// session tracks the negotiated upstream session and recovery state.
	session *sessionState
	// pending tracks in-flight host call IDs for teardown cancellation.
	pending *pendingCalls
	// workers tracks active forwarding and stream listener goroutines.
	workers sync.WaitGroup
	// controlBudget bounds each session control phase (initialize, admit, cancel, delete).
	controlBudget time.Duration
	// admissionErr stores the outcome of notifications/initialized admission.
	admissionErr error
	// admissionAttempted reports whether notifications/initialized has already been processed.
	admissionAttempted bool
}

var _ ctrlbridge.Usecase = (*Service)(nil)

// New constructs a bridge use case with controlBudget bounding control phases (defaults to controlTimeout when <= 0).
func New(upstream Upstream, controlBudget time.Duration) *Service {
	if controlBudget <= 0 {
		controlBudget = controlTimeout
	}
	return &Service{
		upstream: upstream,
		session: &sessionState{
			mu:                 sync.Mutex{},
			state:              Session{},
			initRequest:        mo.None[Frame](),
			initializedRequest: mo.None[Frame](),
			streamCancel:       nil,
			recovering:         nil,
		},
		pending: &pendingCalls{
			mu:  sync.Mutex{},
			ids: make(map[CallID]struct{}),
		},
		workers:            sync.WaitGroup{},
		controlBudget:      controlBudget,
		admissionErr:       errors.New("acknowledge MCP initialization first"),
		admissionAttempted: false,
	}
}

// Dispatch processes one host frame in session order, running initialize and admission synchronously
// and forwarding post-admission frames concurrently on tracked workers.
func (s *Service) Dispatch(
	ctx context.Context,
	ctrlFrame ctrlbridge.Frame,
	ctrlEmit func(context.Context, ctrlbridge.Frame) error,
	reply func(context.Context, ctrlbridge.Reply) error,
) {
	frame := toUpstreamFrame(ctrlFrame)
	emit := adaptEmit(ctrlEmit)
	state := s.session.current()
	switch {
	case state.Version == "":
		s.negotiate(ctx, state, frame, emit, reply)
	case !s.admissionAttempted && frame.Kind == FrameNotification && frame.Method == initializedMethod:
		s.admissionAttempted = true
		s.admissionErr = s.admit(ctx, frame, emit)
		if s.admissionErr != nil {
			logTransportFailure(ctx, s.admissionErr)
		}
	case s.admissionErr != nil:
		rejectFrame(ctx, frame, s.admissionErr, ctrlbridge.FailureNotSent, reply)
	default:
		s.pending.track(frame)
		s.workers.Go(func() { s.forward(ctx, frame, emit, reply) })
	}
}

// Close waits for all active forwarding and stream workers, cancels abandoned calls,
// deletes the upstream session, and closes idle HTTP connections.
func (s *Service) Close(ctx context.Context) error {
	defer s.upstream.CloseIdleConnections()
	s.workers.Wait()
	state := s.session.current()
	cancelErr := s.cancelOutstanding(ctx, state, s.pending.snapshot())
	closeErr := s.release(ctx, state)
	if cancelErr != nil {
		logTransportFailure(ctx, cancelErr)
	}
	return closeErr
}

// negotiate accepts an initialize call and releases any session left by a failed handshake before retrying.
func (s *Service) negotiate(
	ctx context.Context,
	state Session,
	frame Frame,
	emit func(context.Context, Frame) error,
	reply func(context.Context, ctrlbridge.Reply) error,
) {
	if frame.Kind != FrameCall || frame.Method != initializeMethod {
		rejectFrame(ctx, frame, errors.New("initialize the MCP session first"), ctrlbridge.FailureNotSent, reply)
		return
	}
	if err := s.release(ctx, state); err != nil {
		logTransportFailure(ctx, err)
		if ctx.Err() != nil {
			return
		}
	}
	s.initialize(ctx, frame, emit, reply)
}

// release bounds the DELETE separately from the lifetime of RPC calls.
func (s *Service) release(ctx context.Context, state Session) error {
	limit, cancel := context.WithTimeout(ctx, s.controlBudget)
	defer cancel()
	return s.upstream.DeleteSession(limit, state)
}

// initialize captures upstream session metadata before responding to the host.
func (s *Service) initialize(
	ctx context.Context,
	frame Frame,
	emit func(context.Context, Frame) error,
	reply func(context.Context, ctrlbridge.Reply) error,
) {
	res, state, err := s.negotiateSession(ctx, frame, emit)
	if err != nil {
		s.session.set(state, mo.None[Frame]())
		rejectFrame(ctx, frame, err, ctrlbridge.FailureUnavailable, reply)
		return
	}
	retained := mo.None[Frame]()
	if res.RPCError.IsAbsent() {
		retained = mo.Some(frame)
	}
	s.session.set(state, retained)
	_ = reply(ctx, ctrlbridge.Reply{
		ID:      toControllerCallID(res.ResponseID),
		Method:  frame.Method,
		Result:  res.Result,
		RPC:     toControllerRPCError(res.RPCError),
		Failure: ctrlbridge.FailureNone,
		Err:     nil,
	})
}

// negotiateSession posts an initialize call and captures the negotiated session ID and protocol version.
func (s *Service) negotiateSession(
	ctx context.Context,
	frame Frame,
	emit func(context.Context, Frame) error,
) (PostResult, Session, error) {
	limit, cancel := context.WithTimeout(ctx, s.controlBudget)
	defer cancel()
	res, err := s.upstream.Post(limit, Session{}, frame, emit)
	state := Session{
		ID:      res.SessionID,
		Version: "",
	}
	if err != nil || res.RPCError.IsPresent() {
		return res, state, err
	}
	if res.ProtocolVersion == "" {
		return PostResult{}, state, errors.New("initialize reply omitted the MCP protocol version")
	}
	state.Version = res.ProtocolVersion
	return res, state, nil
}

// forward posts the host frame and relays its response, recovering once on a confirmed unknown transport session.
func (s *Service) forward(
	ctx context.Context,
	frame Frame,
	emit func(context.Context, Frame) error,
	reply func(context.Context, ctrlbridge.Reply) error,
) {
	state := s.session.current()
	res, err := s.upstream.Post(ctx, state, frame, emit)
	isRequest := frame.Kind == FrameCall || frame.Kind == FrameNotification
	if errors.Is(err, ErrUnknownSession) && state.ID != "" && isRequest {
		var recovered Session
		recovered, err = s.recover(ctx, state.ID, emit)
		if err == nil {
			res, err = s.upstream.Post(ctx, recovered, frame, emit)
		}
	}
	if err == nil || ctx.Err() == nil {
		s.pending.finish(frame)
	}
	if err != nil {
		rejectFrame(ctx, frame, err, ctrlbridge.FailureUncertainResult, reply)
	} else if res.HasResponse {
		_ = reply(ctx, ctrlbridge.Reply{
			ID:      toControllerCallID(res.ResponseID),
			Method:  frame.Method,
			Result:  res.Result,
			RPC:     toControllerRPCError(res.RPCError),
			Failure: ctrlbridge.FailureNone,
			Err:     nil,
		})
	}
}

// rejectFrame forwards a bridge-level failure to the controller's reply handler.
func rejectFrame(
	ctx context.Context,
	frame Frame,
	err error,
	kind ctrlbridge.FailureKind,
	reply func(context.Context, ctrlbridge.Reply) error,
) {
	id := ctrlbridge.CallID{}
	if frame.Kind == FrameCall {
		id = toControllerCallID(frame.ID)
	}
	_ = reply(ctx, ctrlbridge.Reply{
		ID:      id,
		Method:  frame.Method,
		Result:  nil,
		RPC:     mo.None[ctrlbridge.RPCError](),
		Failure: kind,
		Err:     err,
	})
}

// logTransportFailure keeps the original diagnostic on the bridge's stderr.
func logTransportFailure(ctx context.Context, err error) {
	if ctx.Err() == nil {
		slog.WarnContext(ctx, diagnostic, "error", err)
	}
}

// toUpstreamCallID converts a controller CallID into an upstream CallID.
func toUpstreamCallID(id ctrlbridge.CallID) CallID {
	return CallID{
		IsSet:    id.IsSet,
		IsString: id.IsString,
		Str:      id.Str,
		Num:      id.Num,
	}
}

// toControllerCallID converts an upstream CallID into a controller CallID.
func toControllerCallID(id CallID) ctrlbridge.CallID {
	return ctrlbridge.CallID{
		IsSet:    id.IsSet,
		IsString: id.IsString,
		Str:      id.Str,
		Num:      id.Num,
	}
}

// toUpstreamFrameKind converts a controller FrameKind into an upstream FrameKind.
func toUpstreamFrameKind(kind ctrlbridge.FrameKind) FrameKind {
	switch kind {
	case ctrlbridge.FrameCall:
		return FrameCall
	case ctrlbridge.FrameNotification:
		return FrameNotification
	case ctrlbridge.FrameResponse:
		return FrameResponse
	default:
		return 0
	}
}

// toControllerFrameKind converts an upstream FrameKind into a controller FrameKind.
func toControllerFrameKind(kind FrameKind) ctrlbridge.FrameKind {
	switch kind {
	case FrameCall:
		return ctrlbridge.FrameCall
	case FrameNotification:
		return ctrlbridge.FrameNotification
	case FrameResponse:
		return ctrlbridge.FrameResponse
	default:
		return 0
	}
}

// toUpstreamRPCError converts an optional controller RPCError into an upstream RPCError.
func toUpstreamRPCError(rpc mo.Option[ctrlbridge.RPCError]) mo.Option[RPCError] {
	v, ok := rpc.Get()
	if !ok {
		return mo.None[RPCError]()
	}
	return mo.Some(RPCError{
		Code:    v.Code,
		Message: v.Message,
		Data:    v.Data,
	})
}

// toControllerRPCError converts an optional upstream RPCError into a controller RPCError.
func toControllerRPCError(rpc mo.Option[RPCError]) mo.Option[ctrlbridge.RPCError] {
	v, ok := rpc.Get()
	if !ok {
		return mo.None[ctrlbridge.RPCError]()
	}
	return mo.Some(ctrlbridge.RPCError{
		Code:    v.Code,
		Message: v.Message,
		Data:    v.Data,
	})
}

// toUpstreamFrame converts a controller Frame into an upstream Frame.
func toUpstreamFrame(frame ctrlbridge.Frame) Frame {
	return Frame{
		Kind:   toUpstreamFrameKind(frame.Kind),
		ID:     toUpstreamCallID(frame.ID),
		Method: frame.Method,
		Params: frame.Params,
		Result: frame.Result,
		RPC:    toUpstreamRPCError(frame.RPC),
	}
}

// toControllerFrame converts an upstream Frame into a controller Frame.
func toControllerFrame(frame Frame) ctrlbridge.Frame {
	return ctrlbridge.Frame{
		Kind:   toControllerFrameKind(frame.Kind),
		ID:     toControllerCallID(frame.ID),
		Method: frame.Method,
		Params: frame.Params,
		Result: frame.Result,
		RPC:    toControllerRPCError(frame.RPC),
	}
}

// adaptEmit wraps a controller emit callback so it accepts upstream frames.
func adaptEmit(
	emit func(context.Context, ctrlbridge.Frame) error,
) func(context.Context, Frame) error {
	if emit == nil {
		return nil
	}
	return func(ctx context.Context, frame Frame) error {
		return emit(ctx, toControllerFrame(frame))
	}
}
