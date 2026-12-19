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
	// IsSet reports whether the frame carried an explicit ID field.
	IsSet bool
	// IsString reports whether the ID is encoded as a string rather than an integer.
	IsString bool
	// Str holds the string ID when IsString is true.
	Str string
	// Num holds the integer ID when IsSet is true and IsString is false.
	Num int64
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
	// Code is the JSON-RPC error code.
	Code int64
	// Message is the human-readable error message.
	Message string
	// Data holds the optional raw JSON error payload.
	Data []byte
}

// Frame is an untagged internal representation of an MCP JSON-RPC message.
type Frame struct {
	// Kind classifies whether the frame is a call, notification, or response.
	Kind FrameKind
	// ID identifies a call or response frame.
	ID CallID
	// Method names the JSON-RPC method for calls and notifications.
	Method string
	// Params holds the raw JSON parameters for calls and notifications.
	Params []byte
	// Result holds the raw JSON result for successful responses.
	Result []byte
	// RPC carries the JSON-RPC error for failed responses.
	RPC mo.Option[RPCError]
}

// Session holds the negotiated upstream HTTP session metadata.
type Session struct {
	// ID is the daemon-assigned MCP HTTP session identifier.
	ID string
	// Version is the negotiated MCP protocol version.
	Version string
}

// PostResult carries the upstream outcome of posting one frame.
type PostResult struct {
	// SessionID is the upstream session ID returned by the daemon.
	SessionID string
	// ProtocolVersion is the MCP protocol version returned by an initialize reply.
	ProtocolVersion string
	// HasResponse reports whether the upstream returned a JSON-RPC response frame.
	HasResponse bool
	// ResponseID identifies the matching request for the response.
	ResponseID CallID
	// Result holds the raw JSON result payload when the call succeeded.
	Result []byte
	// RPCError carries the JSON-RPC error when the call failed at protocol level.
	RPCError mo.Option[RPCError]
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
