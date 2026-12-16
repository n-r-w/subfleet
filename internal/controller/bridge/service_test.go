//go:build !integration

package bridge

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestCallIDRoundTrip verifies lossless conversion between SDK JSON-RPC IDs and CallID.
func TestCallIDRoundTrip(t *testing.T) {
	t.Parallel()

	// Arrange representative JSON-RPC IDs including >2^53 integers and string IDs.
	cases := []struct {
		name string
		id   CallID
	}{
		{name: "unset", id: CallID{}},
		{name: "string", id: CallID{
			IsSet:    true,
			IsString: true,
			Str:      "abc",
			Num:      0,
		}},
		{name: "small int", id: CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      7,
		}},
		{name: "large int64", id: CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      9007199254740993,
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by converting CallID to jsonrpc.ID and back.
			wireID, err := toJSONRPCID(tc.id)
			require.NoError(t, err)

			// Assert lossless round-trip.
			assert.Equal(t, tc.id, fromJSONRPCID(wireID))
		})
	}
}

// TestServiceRunDispatchesEmitsRepliesAndCloses verifies controller framing, emit callback, and teardown order.
func TestServiceRunDispatchesEmitsRepliesAndCloses(t *testing.T) {
	t.Parallel()

	// Arrange a mocked Usecase and connected in-memory stdio pipes.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)

	ctrl := gomock.NewController(t)
	uc := NewMockUsecase(ctrl)

	reader, hostWrite := io.Pipe()
	hostRead, writer := io.Pipe()
	bridgeTransport := &mcp.IOTransport{Reader: reader, Writer: writer, MaxLineLength: 0}
	hostTransport := &mcp.IOTransport{Reader: hostRead, Writer: hostWrite, MaxLineLength: 0}
	hostConn, err := hostTransport.Connect(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = hostConn.Close() })

	wantID := CallID{
		IsSet:    true,
		IsString: false,
		Str:      "",
		Num:      9007199254740993,
	}
	uc.EXPECT().
		Dispatch(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Do(func(
			dispatchCtx context.Context,
			frame Frame,
			emit func(context.Context, Frame) error,
			reply func(context.Context, Reply) error,
		) {
			assert.Equal(t, FrameCall, frame.Kind)
			assert.Equal(t, wantID, frame.ID)
			assert.Equal(t, "tools/call", frame.Method)
			require.NoError(t, emit(dispatchCtx, Frame{
				Kind:   FrameNotification,
				ID:     CallID{},
				Method: "notifications/progress",
				Params: []byte(`{"progress":1}`),
				Result: nil,
				RPC:    mo.None[RPCError](),
			}))
			require.NoError(t, reply(dispatchCtx, Reply{
				ID:      frame.ID,
				Method:  frame.Method,
				Result:  []byte(`{"ok":true}`),
				RPC:     mo.None[RPCError](),
				Failure: FailureNone,
				Err:     nil,
			}))
		})
	uc.EXPECT().Close(gomock.Any()).Return(nil)

	done := make(chan error, 1)
	go func() { done <- New(uc).Run(ctx, bridgeTransport) }()

	// Act by sending a call with a large int64 ID, reading the emitted notification and reply, and closing stdin.
	msg, err := jsonrpc.DecodeMessage(
		[]byte(`{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","params":{}}`),
	)
	require.NoError(t, err)
	require.NoError(t, hostConn.Write(ctx, msg))

	gotEvent, err := hostConn.Read(ctx)
	require.NoError(t, err)
	gotReply, err := hostConn.Read(ctx)
	require.NoError(t, err)
	require.NoError(t, hostWrite.Close())

	// Assert the emitted notification, exact numeric response ID, and clean shutdown.
	req, ok := gotEvent.(*jsonrpc.Request)
	require.True(t, ok)
	assert.Equal(t, "notifications/progress", req.Method)

	resp, ok := gotReply.(*jsonrpc.Response)
	require.True(t, ok)
	assert.Equal(t, int64(9007199254740993), resp.ID.Raw())
	assert.JSONEq(t, `{"ok":true}`, string(resp.Result))
	require.NoError(t, <-done)
}

// TestServiceRunErrorSanitizationAndTransportFailures verifies RPC error sanitization and bridge failure mapping.
func TestServiceRunErrorSanitizationAndTransportFailures(t *testing.T) {
	t.Parallel()

	// Arrange cases covering ProtocolAdvice pass-through, -32800 pass-through, method sanitization, and -32000 mapping.
	cases := []struct {
		name        string
		method      string
		reply       Reply
		wantCode    int64
		wantMessage string
	}{
		{
			name:   "protocol advice passes through verbatim",
			method: "tools/call",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "1",
					Num:      0,
				},
				Method: "tools/call",
				Result: nil,
				RPC: mo.Some(RPCError{
					Code:    jsonrpc.CodeInvalidParams,
					Message: "Custom advice message.",
					Data:    []byte(mcpwire.ProtocolAdvice),
				}),
				Failure: FailureNone,
				Err:     nil,
			},
			wantCode:    jsonrpc.CodeInvalidParams,
			wantMessage: "Custom advice message.",
		},
		{
			name:   "request canceled passes through intact",
			method: "tools/call",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "2",
					Num:      0,
				},
				Method: "tools/call",
				Result: nil,
				RPC: mo.Some(RPCError{
					Code:    requestCanceledCode,
					Message: "canceled by client",
					Data:    nil,
				}),
				Failure: FailureNone,
				Err:     nil,
			},
			wantCode:    requestCanceledCode,
			wantMessage: "canceled by client",
		},
		{
			name:   "non-advice tools/call invalid params sanitized",
			method: "tools/call",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "3",
					Num:      0,
				},
				Method: "tools/call",
				Result: nil,
				RPC: mo.Some(RPCError{
					Code:    jsonrpc.CodeInvalidParams,
					Message: "internal sdk decode error",
					Data:    nil,
				}),
				Failure: FailureNone,
				Err:     nil,
			},
			wantCode:    jsonrpc.CodeInvalidParams,
			wantMessage: "Use a name from tools/list and pass arguments as an object.",
		},
		{
			name:   "non-advice method not found sanitized",
			method: "unknown/method",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "4",
					Num:      0,
				},
				Method: "unknown/method",
				Result: nil,
				RPC: mo.Some(RPCError{
					Code:    jsonrpc.CodeMethodNotFound,
					Message: "raw sdk unknown method",
					Data:    nil,
				}),
				Failure: FailureNone,
				Err:     nil,
			},
			wantCode:    jsonrpc.CodeMethodNotFound,
			wantMessage: "Choose a supported method.",
		},
		{
			name:   "transport unavailable mapped to -32000",
			method: "initialize",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "5",
					Num:      0,
				},
				Method:  "initialize",
				Result:  nil,
				RPC:     mo.None[RPCError](),
				Failure: FailureUnavailable,
				Err:     errors.New("dial tcp refused"),
			},
			wantCode:    transportErrorCode,
			wantMessage: unavailableMessage,
		},
		{
			name:   "transport not sent mapped to -32000",
			method: "tools/list",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "6",
					Num:      0,
				},
				Method:  "tools/list",
				Result:  nil,
				RPC:     mo.None[RPCError](),
				Failure: FailureNotSent,
				Err:     errors.New("not initialized"),
			},
			wantCode:    transportErrorCode,
			wantMessage: notSentMessage,
		},
		{
			name:   "transport uncertain result mapped to -32000",
			method: "tools/call",
			reply: Reply{
				ID: CallID{
					IsSet:    true,
					IsString: true,
					Str:      "7",
					Num:      0,
				},
				Method:  "tools/call",
				Result:  nil,
				RPC:     mo.None[RPCError](),
				Failure: FailureUncertainResult,
				Err:     errors.New("eof"),
			},
			wantCode:    transportErrorCode,
			wantMessage: uncertainResultMessage,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			t.Cleanup(cancel)

			ctrl := gomock.NewController(t)
			uc := NewMockUsecase(ctrl)

			reader, hostWrite := io.Pipe()
			hostRead, writer := io.Pipe()
			bridgeTransport := &mcp.IOTransport{Reader: reader, Writer: writer, MaxLineLength: 0}
			hostTransport := &mcp.IOTransport{Reader: hostRead, Writer: hostWrite, MaxLineLength: 0}
			hostConn, err := hostTransport.Connect(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { _ = hostConn.Close() })

			uc.EXPECT().
				Dispatch(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				Do(func(
					dispatchCtx context.Context,
					_ Frame,
					_ func(context.Context, Frame) error,
					reply func(context.Context, Reply) error,
				) {
					require.NoError(t, reply(dispatchCtx, tc.reply))
				})
			uc.EXPECT().Close(gomock.Any()).Return(nil)

			done := make(chan error, 1)
			go func() { done <- New(uc).Run(ctx, bridgeTransport) }()

			// Act by sending a request and reading the sanitized response.
			wireID, err := toJSONRPCID(tc.reply.ID)
			require.NoError(t, err)
			require.NoError(t, hostConn.Write(ctx, &jsonrpc.Request{
				ID:     wireID,
				Method: tc.method,
				Params: nil,
				Extra:  nil,
			}))

			got, err := hostConn.Read(ctx)
			require.NoError(t, err)
			require.NoError(t, hostWrite.Close())
			require.NoError(t, <-done)

			// Assert exact error code, sanitized message, and stripped internal Data.
			resp, ok := got.(*jsonrpc.Response)
			require.True(t, ok)
			rpcErr, ok := errors.AsType[*jsonrpc.Error](resp.Error)
			require.True(t, ok)
			assert.Equal(t, tc.wantCode, rpcErr.Code)
			assert.Equal(t, tc.wantMessage, rpcErr.Message)
			assert.Nil(t, rpcErr.Data)
		})
	}
}
