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

	daemonmcp "github.com/n-r-w/subfleet/internal/controller/mcp"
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

	// diagnostic identifies operator-side forwarding failures.
	diagnostic = "subfleet MCP bridge transport failure"
)

// Options selects the daemon listener and connection identity.
type Options struct {
	Endpoint       string
	SessionID      mo.Option[string]
	ManagedByHooks bool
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
		logTransportFailure(teardown, cancelErr)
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
					logTransportFailure(ctx, admissionErr)
				}
			case admissionErr != nil:
				p.reject(ctx, request, admissionErr, notSent)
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
		p.reject(ctx, request, errors.New("initialize the MCP session first"), notSent)
		return
	}
	if err := p.release(ctx, state); err != nil {
		logTransportFailure(ctx, err)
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

// initialize captures upstream session metadata before responding to the host.
func (p proxy) initialize(ctx context.Context, request *jsonrpc.Request) {
	response, state, err := p.negotiateSession(ctx, request)
	if err != nil {
		p.session.set(state, nil)
		const unavailable = "Could not establish a connection."
		p.reject(ctx, request, err, unavailable)
		return
	}
	var retained *jsonrpc.Request
	if response.Error == nil {
		retained = request
	}
	p.session.set(state, retained)
	p.reply(ctx, request, response)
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
		p.reject(ctx, request, err, uncertainResult)
	} else if response != nil {
		p.reply(ctx, request, response)
	}
}

// reply separates SDK diagnostics from protocol advice while forwarding cancellation responses intact.
func (p proxy) reply(ctx context.Context, request *jsonrpc.Request, response *jsonrpc.Response) {
	const requestCanceled = -32800
	if rpc, ok := errors.AsType[*jsonrpc.Error](response.Error); ok && rpc.Code != requestCanceled {
		message := rpc.Message
		if string(rpc.Data) != daemonmcp.ProtocolAdvice {
			slog.WarnContext(ctx, diagnostic, "error", rpc, "code", rpc.Code, "data", string(rpc.Data))
			message = protocolMessage(request.Method, rpc.Code)
		}
		response.Error = &jsonrpc.Error{Code: rpc.Code, Message: message, Data: nil}
	}
	_ = p.write(ctx, response)
}

// protocolMessage describes malformed calls without copying the SDK's decoding diagnostics.
func protocolMessage(method string, code int64) string {
	const (
		invalid     = "Check the request method and parameter types."
		unknown     = "Choose a supported method."
		preview     = "Choose a name from prompts/list and omit arguments."
		list        = "List prompts without a cursor, or use the previous nextCursor."
		tools       = "Use a name from tools/list and pass arguments as an object."
		getPrompt   = "prompts/get"
		listPrompts = "prompts/list"
		callTool    = "tools/call"
	)
	switch code {
	case jsonrpc.CodeInvalidParams, jsonrpc.CodeInvalidRequest, jsonrpc.CodeParseError:
		switch method {
		case getPrompt:
			return preview
		case listPrompts:
			return list
		case callTool:
			return tools
		}
		return invalid
	case jsonrpc.CodeMethodNotFound:
		return unknown
	default:
		return uncertainResult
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

// notSent distinguishes failed admission from loss of a reply after dispatch.
const notSent = "The request was not sent. Establish a connection first."

// uncertainResult warns that losing a reply does not roll back the work.
const uncertainResult = "Could not confirm the result. Check for effects before repeating the request."

// logTransportFailure keeps the original diagnostic on the bridge's stderr.
func logTransportFailure(ctx context.Context, err error) {
	if ctx.Err() == nil {
		slog.WarnContext(ctx, diagnostic, "error", err)
	}
}

// reject reports a transport failure to the operator and sends only the selected guidance on stdio.
func (p proxy) reject(ctx context.Context, request *jsonrpc.Request, err error, message string) {
	logTransportFailure(ctx, err)
	if ctx.Err() != nil || request == nil || !request.IsCall() {
		return
	}
	rpc := &jsonrpc.Error{Code: transportErrorCode, Message: message, Data: nil}
	_ = p.write(ctx, &jsonrpc.Response{ID: request.ID, Error: rpc, Result: nil, Extra: nil})
}
