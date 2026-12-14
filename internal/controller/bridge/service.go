// Package bridge forwards MCP between a stdio host and the local HTTP daemon.
package bridge

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
)

const (
	// initializeMethod negotiates a session and protocol with the daemon.
	initializeMethod = "initialize"

	// initializedMethod acknowledges the negotiated session before normal calls begin.
	initializedMethod = "notifications/initialized"

	// transportErrorCode distinguishes bridge failures from upstream JSON-RPC replies.
	transportErrorCode = -32000

	// controlTimeout bounds each session control phase, not tool execution or the live GET.
	controlTimeout = 5 * time.Second

	// diagnostic reports a forwarding failure that has no JSON-RPC request ID.
	diagnostic = "subfleet MCP bridge transport failure"
)

// Options selects the daemon listener and connection identity.
type Options struct {
	Endpoint  string
	SessionID mo.Option[string]
}

// proxy forwards one stdio connection without interpreting its tool messages.
type proxy struct {
	stdio         mcp.Connection
	upstream      upstream
	session       *sessionState
	stop          context.CancelCauseFunc
	controlBudget time.Duration
}

// Run serves a single stdio connection until input closes, the host disappears, or ctx is canceled.
func Run(ctx context.Context, options Options, stdio *mcp.IOTransport) error {
	return runWithControlBudget(ctx, options, stdio, controlTimeout)
}

// runWithControlBudget serves one connection with a budget for each control phase.
func runWithControlBudget(ctx context.Context, options Options, stdio *mcp.IOTransport, budget time.Duration) error {
	conn, err := stdio.Connect(ctx)
	if err != nil {
		return fmt.Errorf("open MCP stdio: %w", err)
	}
	run, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	p := proxy{
		stdio:    conn,
		upstream: newUpstream(options),
		session: &sessionState{
			mu:                 sync.Mutex{},
			state:              session{},
			initRequest:        nil,
			initializedRequest: nil,
			streamCancel:       nil,
			recovering:         nil,
		},
		stop:          stop,
		controlBudget: budget,
	}
	defer p.upstream.client.CloseIdleConnections()
	return p.run(run)
}

// run keeps initialization ordered and shuts down active forwarding before deleting the session.
func (p proxy) run(ctx context.Context) error {
	var workers sync.WaitGroup
	pending := pendingCalls{
		mu:  sync.Mutex{},
		ids: make(map[jsonrpc.ID]struct{}),
	}
	frames := make(chan jsonrpc.Message)
	workers.Go(func() { p.read(ctx, frames) })
	p.dispatch(ctx, frames, &workers, &pending)

	stdioErr := p.stdio.Close()
	workers.Wait()
	state := p.session.current()
	teardown := context.WithoutCancel(ctx)
	cancelErr := p.cancelOutstanding(teardown, state, pending.ids)
	closeErr := p.release(teardown, state)
	if cancelErr != nil {
		p.report(teardown, nil, cancelErr)
	}
	cause := context.Cause(ctx)
	if errors.Is(cause, io.EOF) || errors.Is(cause, context.Canceled) {
		cause = nil
	}
	return errors.Join(cause, stdioErr, closeErr)
}

// dispatch completes admission before letting independent exchanges overlap.
func (p proxy) dispatch(
	ctx context.Context, frames <-chan jsonrpc.Message, workers *sync.WaitGroup, pending *pendingCalls,
) {
	admissionErr := errors.New("acknowledge MCP initialization first")
	admissionAttempted := false
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-frames:
			request, _ := msg.(*jsonrpc.Request)
			state := p.session.current()
			switch {
			case state.version == "":
				p.negotiate(ctx, state, request)
			case !admissionAttempted && request != nil && request.Method == initializedMethod && !request.IsCall():
				admissionAttempted = true
				admissionErr = p.admit(ctx, request, workers)
				if admissionErr != nil {
					p.report(ctx, nil, admissionErr)
				}
			case admissionErr != nil:
				p.report(ctx, request, admissionErr)
			default:
				pending.track(request)
				workers.Go(func() { p.forward(ctx, msg, request, pending, workers) })
			}
		}
	}
}

// negotiate accepts an initialize call and releases any session left by a failed handshake before retrying.
func (p proxy) negotiate(ctx context.Context, state session, request *jsonrpc.Request) {
	if request == nil || request.Method != initializeMethod || !request.IsCall() {
		p.report(ctx, request, errors.New("initialize the MCP session first"))
		return
	}
	if err := p.release(ctx, state); err != nil {
		p.report(ctx, nil, err)
		if ctx.Err() != nil {
			return
		}
	}
	p.initialize(ctx, request)
}

// release bounds the DELETE separately from the lifetime of RPC calls.
func (p proxy) release(ctx context.Context, state session) error {
	limit, cancel := context.WithTimeout(ctx, p.controlBudget)
	defer cancel()
	return p.upstream.close(limit, state)
}

// read cancels HTTP work on a stdio disconnect, even during initialization.
func (p proxy) read(ctx context.Context, frames chan<- jsonrpc.Message) {
	for {
		msg, err := p.stdio.Read(ctx)
		if err != nil {
			p.stop(fmt.Errorf("read MCP stdio: %w", err))
			return
		}
		select {
		case frames <- msg:
		case <-ctx.Done():
			return
		}
	}
}

// initialize captures upstream session metadata before sending the unchanged reply to the host.
func (p proxy) initialize(ctx context.Context, request *jsonrpc.Request) {
	response, state, err := p.negotiateSession(ctx, request)
	if err != nil {
		p.session.set(state, nil)
		p.report(ctx, request, err)
		return
	}
	var retained *jsonrpc.Request
	if response.Error == nil {
		retained = request
	}
	p.session.set(state, retained)
	_ = p.write(ctx, response)
}

// negotiateSession posts an initialize call and extracts the negotiated protocol version.
func (p proxy) negotiateSession(ctx context.Context, request *jsonrpc.Request) (*jsonrpc.Response, session, error) {
	limit, cancel := context.WithTimeout(ctx, p.controlBudget)
	defer cancel()
	response, state, err := p.upstream.post(limit, session{}, request, p.writer(ctx))
	if err != nil || response.Error != nil {
		return response, state, err
	}
	var result struct {
		Version string `json:"protocolVersion"`
	}
	if unmarshalErr := jsonv2.Unmarshal(response.Result, &result); unmarshalErr != nil {
		return nil, state, unmarshalErr
	}
	if result.Version == "" {
		return nil, state, errors.New("initialize reply omitted the MCP protocol version")
	}
	state.version = result.Version
	return response, state, nil
}

// forward posts the host frame and relays its response, recovering once on a confirmed unknown transport session.
func (p proxy) forward(
	ctx context.Context,
	msg jsonrpc.Message,
	request *jsonrpc.Request,
	pending *pendingCalls,
	workers *sync.WaitGroup,
) {
	state := p.session.current()
	response, _, err := p.upstream.post(ctx, state, msg, p.writer(ctx))
	if errors.Is(err, errUnknownSession) && state.id != "" && request != nil {
		var recovered session
		recovered, err = p.recover(ctx, state.id, workers)
		if err == nil {
			response, _, err = p.upstream.post(ctx, recovered, msg, p.writer(ctx))
		}
	}
	if err == nil || ctx.Err() == nil {
		pending.finish(request)
	}
	if err != nil {
		p.report(ctx, request, err)
	} else if response != nil {
		_ = p.write(ctx, response)
	}
}

// writer binds the stdio writer to the lifetime of the forwarding operation.
func (p proxy) writer(ctx context.Context) func(jsonrpc.Message) error {
	return func(msg jsonrpc.Message) error { return p.write(ctx, msg) }
}

// write uses the SDK's serialized stdio writer and stops forwarding if the host can no longer read.
func (p proxy) write(ctx context.Context, msg jsonrpc.Message) error {
	if err := p.stdio.Write(ctx, msg); err != nil {
		if ctx.Err() == nil {
			p.stop(fmt.Errorf("write MCP stdio: %w", err))
		}
		return err
	}
	return nil
}

// report matches a transport error to the original call without including its arguments.
func (p proxy) report(ctx context.Context, request *jsonrpc.Request, err error) {
	if ctx.Err() != nil {
		return
	}
	if request == nil || !request.IsCall() {
		slog.WarnContext(ctx, diagnostic, "error", err)
		return
	}
	rpc := &jsonrpc.Error{Code: transportErrorCode, Message: err.Error(), Data: nil}
	_ = p.write(ctx, &jsonrpc.Response{ID: request.ID, Error: rpc, Result: nil, Extra: nil})
}
