package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

const (
	// transportErrorCode distinguishes bridge failures from upstream JSON-RPC replies.
	transportErrorCode = -32000

	// requestCanceledCode identifies JSON-RPC request cancellation errors forwarded intact.
	requestCanceledCode = -32800

	// diagnostic identifies operator-side forwarding failures.
	diagnostic = "subfleet MCP bridge transport failure"

	// unavailableMessage explains a failed upstream connection attempt.
	unavailableMessage = "Could not establish a connection."

	// notSentMessage distinguishes failed admission from loss of a reply after dispatch.
	notSentMessage = "The request was not sent. Establish a connection first."

	// uncertainResultMessage warns that losing a reply does not roll back the work.
	uncertainResultMessage = "Could not confirm the result. Check for effects before repeating the request."
)

// Service adapts a stdio MCP transport to the bridge use case.
type Service struct {
	usecase Usecase
}

// New constructs a stdio MCP bridge controller backed by usecase.
func New(usecase Usecase) *Service {
	return &Service{usecase: usecase}
}

// Run serves a single stdio connection until input closes, the host disappears, or ctx is canceled.
func (s *Service) Run(ctx context.Context, stdio *mcp.IOTransport) error {
	conn, err := stdio.Connect(ctx)
	if err != nil {
		return fmt.Errorf("open MCP stdio: %w", err)
	}
	runCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	frames := make(chan jsonrpc.Message)
	var reader sync.WaitGroup
	reader.Go(func() { s.read(runCtx, conn, stop, frames) })

	s.loop(runCtx, conn, stop, frames)

	stdioErr := conn.Close()
	reader.Wait()
	teardown := context.WithoutCancel(runCtx)
	closeErr := s.usecase.Close(teardown)
	cause := context.Cause(runCtx)
	if errors.Is(cause, io.EOF) || errors.Is(cause, context.Canceled) {
		cause = nil
	}
	return errors.Join(cause, stdioErr, closeErr)
}

// read cancels bridge work on a stdio disconnect, even during initialization.
func (s *Service) read(
	ctx context.Context,
	conn mcp.Connection,
	stop context.CancelCauseFunc,
	frames chan<- jsonrpc.Message,
) {
	for {
		msg, err := conn.Read(ctx)
		if err != nil {
			stop(fmt.Errorf("read MCP stdio: %w", err))
			return
		}
		select {
		case frames <- msg:
		case <-ctx.Done():
			return
		}
	}
}

// loop translates inbound stdio messages and dispatches them through the bridge use case.
func (s *Service) loop(
	ctx context.Context,
	conn mcp.Connection,
	stop context.CancelCauseFunc,
	frames <-chan jsonrpc.Message,
) {
	emit := func(emitCtx context.Context, frame Frame) error {
		msg, err := toJSONRPCMessage(frame)
		if err != nil {
			logTransportFailure(emitCtx, err)
			return err
		}
		return writeStdio(emitCtx, conn, stop, msg)
	}
	reply := func(replyCtx context.Context, rep Reply) error {
		return handleReply(replyCtx, conn, stop, rep)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-frames:
			frame, err := fromJSONRPCMessage(msg)
			if err != nil {
				logTransportFailure(ctx, err)
				continue
			}
			s.usecase.Dispatch(ctx, frame, emit, reply)
		}
	}
}

// handleReply writes either a sanitized upstream JSON-RPC response or a bridge transport rejection.
func handleReply(
	ctx context.Context,
	conn mcp.Connection,
	stop context.CancelCauseFunc,
	rep Reply,
) error {
	if rep.Failure != FailureNone {
		logTransportFailure(ctx, rep.Err)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !rep.ID.IsSet {
			return nil
		}
		id, err := toJSONRPCID(rep.ID)
		if err != nil {
			logTransportFailure(ctx, err)
			return err
		}
		rpc := &jsonrpc.Error{Code: transportErrorCode, Message: failureMessage(rep.Failure), Data: nil}
		return writeStdio(ctx, conn, stop, &jsonrpc.Response{ID: id, Error: rpc, Result: nil, Extra: nil})
	}

	id, err := toJSONRPCID(rep.ID)
	if err != nil {
		logTransportFailure(ctx, err)
		return err
	}
	var rpcErr error
	if rpc, ok := rep.RPC.Get(); ok {
		if rpc.Code == requestCanceledCode {
			rpcErr = &jsonrpc.Error{Code: rpc.Code, Message: rpc.Message, Data: rpc.Data}
		} else {
			message := rpc.Message
			if string(rpc.Data) != mcpwire.ProtocolAdvice {
				raw := &jsonrpc.Error{Code: rpc.Code, Message: rpc.Message, Data: rpc.Data}
				slog.WarnContext(ctx, diagnostic, "error", raw, "code", rpc.Code, "data", string(rpc.Data))
				message = protocolMessage(rep.Method, rpc.Code)
			}
			rpcErr = &jsonrpc.Error{Code: rpc.Code, Message: message, Data: nil}
		}
	}
	return writeStdio(ctx, conn, stop, &jsonrpc.Response{ID: id, Result: rep.Result, Error: rpcErr, Extra: nil})
}

// writeStdio uses the SDK's serialized stdio writer and stops forwarding if the host can no longer read.
func writeStdio(
	ctx context.Context,
	conn mcp.Connection,
	stop context.CancelCauseFunc,
	msg jsonrpc.Message,
) error {
	if err := conn.Write(ctx, msg); err != nil {
		if ctx.Err() == nil {
			stop(fmt.Errorf("write MCP stdio: %w", err))
		}
		return err
	}
	return nil
}

// failureMessage maps a bridge failure kind to its stable agent-facing message.
func failureMessage(kind FailureKind) string {
	switch kind {
	case FailureUnavailable:
		return unavailableMessage
	case FailureNotSent:
		return notSentMessage
	case FailureUncertainResult:
		return uncertainResultMessage
	case FailureNone:
		return ""
	default:
		return uncertainResultMessage
	}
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
		return uncertainResultMessage
	}
}

// logTransportFailure keeps the original diagnostic on the bridge's stderr.
func logTransportFailure(ctx context.Context, err error) {
	if ctx.Err() == nil {
		slog.WarnContext(ctx, diagnostic, "error", err)
	}
}
