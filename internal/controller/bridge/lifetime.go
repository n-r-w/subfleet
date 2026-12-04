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
func (p proxy) admit(
	ctx context.Context, state session, request *jsonrpc.Request, workers *sync.WaitGroup,
) error {
	limit, cancel := context.WithTimeout(ctx, p.controlBudget)
	_, _, err := p.upstream.post(limit, state, request, p.writer(ctx))
	cancel()
	if err != nil {
		return err
	}
	return p.startStream(ctx, state, workers)
}

// startStream bounds establishment without attaching a deadline to the admitted stream.
func (p proxy) startStream(ctx context.Context, state session, workers *sync.WaitGroup) error {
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
		return err
	}
	workers.Go(func() {
		defer cancel(nil)
		p.listen(streamCtx, body)
	})
	return nil
}

// listen relays server messages until the admitted GET ends or the host disconnects.
func (p proxy) listen(ctx context.Context, body io.ReadCloser) {
	defer func() { _ = body.Close() }()
	for msg, err := range streamMessages(body) {
		if err != nil {
			p.report(ctx, nil, fmt.Errorf("read MCP GET stream: %w", err))
			return
		}
		if writeErr := p.write(ctx, msg); writeErr != nil {
			return
		}
	}
}
