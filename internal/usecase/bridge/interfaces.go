// Package bridge orchestrates MCP bridge session lifecycle, forwarding, recovery, and teardown.
package bridge

import (
	"context"
	"errors"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=bridge -build_constraint=!integration

// ErrUnknownSession reports a daemon rejection confirming a stateful upstream session ID is unknown before dispatch.
var ErrUnknownSession = errors.New("unknown upstream MCP session")

// CallID losslessly represents a JSON-RPC 2.0 request identifier as a comparable value.
type CallID struct {
	IsSet    bool
	IsString bool
	Str      string
	Num      int64
}

// FrameKind classifies a JSON-RPC frame exchanged with the upstream daemon.
type FrameKind int

const (
	// FrameCall is a JSON-RPC request that expects a matching response.
	FrameCall FrameKind = iota + 1
	// FrameNotification is a JSON-RPC request without an ID.
	FrameNotification
	// FrameResponse is a JSON-RPC response frame.
	FrameResponse
)

// RPCError carries a structured JSON-RPC error without wire tags or SDK types.
type RPCError struct {
	Code    int64
	Message string
	Data    []byte
}

// Frame is an untagged internal representation of an MCP JSON-RPC message.
type Frame struct {
	Kind   FrameKind
	ID     CallID
	Method string
	Params []byte
	Result []byte
	RPC    mo.Option[RPCError]
}

// Session holds the negotiated upstream HTTP session metadata.
type Session struct {
	ID      string
	Version string
}

// PostResult carries the upstream outcome of posting one frame.
type PostResult struct {
	SessionID       string
	ProtocolVersion string
	HasResponse     bool
	ResponseID      CallID
	Result          []byte
	RPCError        mo.Option[RPCError]
}

// Stream reads unsolicited server frames from an admitted upstream GET SSE stream.
type Stream interface {
	Next() (Frame, bool, error)
	Close() error
}

// Upstream transports MCP frames to the local daemon over Streamable HTTP.
type Upstream interface {
	Post(
		ctx context.Context,
		session Session,
		frame Frame,
		emit func(context.Context, Frame) error,
	) (PostResult, error)
	OpenStream(ctx context.Context, session Session) (Stream, error)
	CancelCall(ctx context.Context, session Session, id CallID) error
	DeleteSession(ctx context.Context, session Session) error
	CloseIdleConnections()
}
