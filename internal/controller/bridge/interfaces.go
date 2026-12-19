// Package bridge forwards MCP frames between a stdio host and the bridge use case.
package bridge

import (
	"context"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=bridge -build_constraint=!integration

// CallID losslessly represents a JSON-RPC 2.0 request identifier as a comparable value.
type CallID struct {
	// IsSet reports whether the identifier is present (false for notifications).
	IsSet bool
	// IsString reports whether the identifier uses Str instead of Num.
	IsString bool
	// Str holds the string identifier when IsString is true.
	Str string
	// Num holds the integer identifier when IsSet is true and IsString is false.
	Num int64
}

// FrameKind classifies a JSON-RPC frame exchanged across the bridge.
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
	// Code is the numeric JSON-RPC error code.
	Code int64
	// Message is the error summary text.
	Message string
	// Data holds the raw optional JSON error payload.
	Data []byte
}

// Frame is an untagged internal representation of an MCP JSON-RPC message.
type Frame struct {
	// Kind classifies whether the frame is a call, notification, or response.
	Kind FrameKind
	// ID identifies the JSON-RPC call or response; unset for notifications.
	ID CallID
	// Method names the JSON-RPC procedure for call and notification frames.
	Method string
	// Params holds the raw JSON parameters for call and notification frames.
	Params []byte
	// Result holds the raw JSON result payload for response frames.
	Result []byte
	// RPC carries the error payload when a response frame represents failure.
	RPC mo.Option[RPCError]
}

// FailureKind classifies a bridge-level transport or admission failure for agent-facing guidance.
type FailureKind int

const (
	// FailureNone indicates the reply carries an upstream JSON-RPC response rather than a bridge failure.
	FailureNone FailureKind = iota
	// FailureUnavailable indicates the bridge could not establish an upstream connection.
	FailureUnavailable
	// FailureNotSent indicates a frame was rejected before dispatch.
	FailureNotSent
	// FailureUncertainResult indicates a failure after dispatch where effects cannot be confirmed.
	FailureUncertainResult
)

// Reply carries either an upstream JSON-RPC response or a bridge-level failure for a host frame.
type Reply struct {
	// ID correlates the reply with the originating host request.
	ID CallID
	// Method names the originating request method for error sanitization.
	Method string
	// Result holds the raw JSON result payload for a successful response.
	Result []byte
	// RPC carries an upstream JSON-RPC error when present.
	RPC mo.Option[RPCError]
	// Failure classifies a bridge-level transport or admission error.
	Failure FailureKind
	// Err holds the underlying operator-facing failure cause.
	Err error
}

// Usecase orchestrates MCP session handshake, admission, forwarding, recovery, and teardown.
type Usecase interface {
	Dispatch(
		ctx context.Context,
		frame Frame,
		emit func(context.Context, Frame) error,
		reply func(context.Context, Reply) error,
	)
	Close(ctx context.Context) error
}
