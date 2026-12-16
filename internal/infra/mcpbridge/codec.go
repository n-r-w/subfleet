package mcpbridge

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/samber/mo"

	bridgeuc "github.com/n-r-w/subfleet/internal/usecase/bridge"
)

const (
	// maxExactFloatInt is the largest integer magnitude represented losslessly in float64.
	maxExactFloatInt = int64(1) << 53

	// idDecodePrefix and idDecodeSuffix wrap a large int64 ID for lossless jsonrpc decoding without encoding/json v1.
	idDecodePrefix = `{"jsonrpc":"2.0","id":`
	idDecodeSuffix = `,"method":"_"}`

	// fallbackErrorCode is used if a non-WireError error appears on a decoded JSON-RPC response.
	fallbackErrorCode = -32000
)

// fromJSONRPCID converts an SDK JSON-RPC ID into a lossless comparable CallID.
func fromJSONRPCID(id jsonrpc.ID) bridgeuc.CallID {
	switch value := id.Raw().(type) {
	case string:
		return bridgeuc.CallID{
			IsSet:    true,
			IsString: true,
			Str:      value,
			Num:      0,
		}
	case int64:
		return bridgeuc.CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      value,
		}
	default:
		return bridgeuc.CallID{}
	}
}

// toJSONRPCID converts a comparable CallID back to an SDK JSON-RPC ID without losing numeric precision or type.
func toJSONRPCID(id bridgeuc.CallID) (jsonrpc.ID, error) {
	if !id.IsSet {
		return jsonrpc.ID{}, nil
	}
	if id.IsString {
		return jsonrpc.MakeID(id.Str)
	}
	if id.Num >= -maxExactFloatInt && id.Num <= maxExactFloatInt {
		return jsonrpc.MakeID(float64(id.Num))
	}
	raw := idDecodePrefix + strconv.FormatInt(id.Num, 10) + idDecodeSuffix
	msg, err := jsonrpc.DecodeMessage([]byte(raw))
	if err != nil {
		return jsonrpc.ID{}, fmt.Errorf("encode numeric JSON-RPC ID: %w", err)
	}
	req, ok := msg.(*jsonrpc.Request)
	if !ok {
		return jsonrpc.ID{}, errors.New("encode numeric JSON-RPC ID: unexpected message type")
	}
	return req.ID, nil
}

// toJSONRPCMessage encodes an untagged bridge Frame into an SDK JSON-RPC wire message.
func toJSONRPCMessage(frame bridgeuc.Frame) (jsonrpc.Message, error) {
	id, err := toJSONRPCID(frame.ID)
	if err != nil {
		return nil, err
	}
	switch frame.Kind {
	case bridgeuc.FrameCall, bridgeuc.FrameNotification:
		return &jsonrpc.Request{
			ID:     id,
			Method: frame.Method,
			Params: frame.Params,
			Extra:  nil,
		}, nil
	case bridgeuc.FrameResponse:
		var rpcErr error
		if rpc, ok := frame.RPC.Get(); ok {
			rpcErr = &jsonrpc.Error{
				Code:    rpc.Code,
				Message: rpc.Message,
				Data:    rpc.Data,
			}
		}
		return &jsonrpc.Response{
			ID:     id,
			Result: frame.Result,
			Error:  rpcErr,
			Extra:  nil,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported bridge frame kind %d", frame.Kind)
	}
}

// toFrame converts an unsolicited JSON-RPC message from an SSE stream into an untagged Frame.
func toFrame(msg jsonrpc.Message) (bridgeuc.Frame, error) {
	switch typed := msg.(type) {
	case *jsonrpc.Request:
		kind := bridgeuc.FrameNotification
		if typed.IsCall() {
			kind = bridgeuc.FrameCall
		}
		return bridgeuc.Frame{
			Kind:   kind,
			ID:     fromJSONRPCID(typed.ID),
			Method: typed.Method,
			Params: typed.Params,
			Result: nil,
			RPC:    mo.None[bridgeuc.RPCError](),
		}, nil
	case *jsonrpc.Response:
		return bridgeuc.Frame{
			Kind:   bridgeuc.FrameResponse,
			ID:     fromJSONRPCID(typed.ID),
			Method: "",
			Params: nil,
			Result: typed.Result,
			RPC:    toRPCErrorOption(typed.Error),
		}, nil
	default:
		return bridgeuc.Frame{}, fmt.Errorf("unsupported SSE JSON-RPC message type %T", msg)
	}
}

// toPostResult converts a matched JSON-RPC call response into an untagged PostResult.
func toPostResult(sessionID string, response *jsonrpc.Response) bridgeuc.PostResult {
	return bridgeuc.PostResult{
		SessionID:       sessionID,
		ProtocolVersion: "",
		HasResponse:     true,
		ResponseID:      fromJSONRPCID(response.ID),
		Result:          response.Result,
		RPCError:        toRPCErrorOption(response.Error),
	}
}

// toRPCErrorOption extracts a structured RPCError from a JSON-RPC response error.
func toRPCErrorOption(err error) mo.Option[bridgeuc.RPCError] {
	if err == nil {
		return mo.None[bridgeuc.RPCError]()
	}
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return mo.Some(bridgeuc.RPCError{
			Code:    rpc.Code,
			Message: rpc.Message,
			Data:    rpc.Data,
		})
	}
	return mo.Some(bridgeuc.RPCError{
		Code:    fallbackErrorCode,
		Message: err.Error(),
		Data:    nil,
	})
}
