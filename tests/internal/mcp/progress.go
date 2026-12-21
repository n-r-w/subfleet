//go:build integration

package mcp

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// progressOptions observes SDK notifications only on connections that request a transcript.
func (h *Clients) progressOptions(in StdioRequest) *mcp.ClientOptions {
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

// AwaitProgress validates the next notification, optionally skipping a previous call's token.
func (h *Clients) AwaitProgress(ctx context.Context, in struct {
	Client string  `json:"client"`
	Token  string  `json:"token"`
	After  float64 `json:"after"`
	// IgnoreToken identifies buffered notifications from a previous call.
	IgnoreToken string `json:"ignore_token"`
},
) (any, error) {
	queue := h.progress[in.Client]
	if queue == nil {
		return nil, fmt.Errorf("client %q is not observing progress", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	for {
		select {
		case <-limit.Done():
			return nil, fmt.Errorf("wait for MCP progress %q: %w", in.Token, limit.Err())
		case next := <-queue:
			// A finished call can leave progress buffered on a reused connection.
			if in.IgnoreToken != "" && next.ProgressToken == in.IgnoreToken {
				continue
			}
			if next.ProgressToken != in.Token || next.Progress <= in.After || next.Message == "" {
				return nil, fmt.Errorf("unexpected or unordered MCP progress: %v", next)
			}
			return map[string]any{"progress": next.Progress, "message": next.Message}, nil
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
