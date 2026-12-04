//go:build integration

package mcp

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// progressOptions observes SDK notifications only on connections that request a transcript.
func (h *Clients) progressOptions(in ConnectRequest) *mcp.ClientOptions {
	if !in.ObserveProgress {
		return nil
	}
	queue := make(chan mcp.ProgressNotificationParams, 16)
	h.progress[in.Client] = queue
	//nolint:exhaustruct_v5 // The SDK defaults unrelated handlers and client capabilities.
	return &mcp.ClientOptions{
		ProgressNotificationHandler: func(ctx context.Context, req *mcp.ProgressNotificationClientRequest) {
			select {
			case queue <- *req.Params:
			case <-ctx.Done():
			}
		},
	}
}

// AwaitProgress collects notifications up to the requested message and checks their order and token.
func (h *Clients) AwaitProgress(ctx context.Context, in struct {
	Client  string  `json:"client"`
	Token   string  `json:"token"`
	Message string  `json:"message"`
	After   float64 `json:"after"`
},
) (any, error) {
	queue := h.progress[in.Client]
	if queue == nil {
		return nil, fmt.Errorf("client %q is not observing progress", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	previous := in.After
	for {
		select {
		case <-limit.Done():
			return nil, fmt.Errorf("wait for MCP progress %q: %w", in.Message, limit.Err())
		case next := <-queue:
			if next.ProgressToken != in.Token || next.Progress <= previous {
				return nil, fmt.Errorf("unexpected or unordered MCP progress: %v", next)
			}
			if next.Message == in.Message {
				return map[string]any{"progress": next.Progress, "message": next.Message}, nil
			}
			previous = next.Progress
		}
	}
}

// Finish observes the ordinary result of a pending SDK call without stopping the daemon.
func (h *Clients) Finish(ctx context.Context, in struct {
	Client string `json:"client"`
},
) (any, error) {
	done := h.pending[in.Client].done
	if done == nil {
		return nil, fmt.Errorf("no pending call on %q", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	select {
	case result := <-done:
		delete(h.pending, in.Client)
		return result.reply, result.err
	case <-limit.Done():
		return nil, fmt.Errorf("pending MCP call did not return: %w", limit.Err())
	}
}
