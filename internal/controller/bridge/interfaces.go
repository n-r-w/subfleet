// Package bridge forwards MCP frames between a stdio host and the bridge use case.
package bridge

import (
	"context"

	"github.com/samber/mo"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=bridge -build_constraint=!integration

// CallID losslessly represents a JSON-RPC 2.0 request identifier as a comparable value.
type CallID struct {
	IsSet    bool
	IsString bool
	Str      string
	Num      int64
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
	ID      CallID
	Method  string
	Result  []byte
	RPC     mo.Option[RPCError]
	Failure FailureKind
	Err     error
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
