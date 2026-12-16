package bridge

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/samber/mo"
)

const (
	// maxExactFloatInt is the largest integer magnitude represented losslessly in float64.
	maxExactFloatInt = int64(1) << 53

	// idDecodePrefix and idDecodeSuffix wrap a large int64 ID for lossless jsonrpc decoding without encoding/json v1.
	idDecodePrefix = `{"jsonrpc":"2.0","id":`
	idDecodeSuffix = `,"method":"_"}`
)

// fromJSONRPCID converts an SDK JSON-RPC ID into a lossless comparable CallID.
func fromJSONRPCID(id jsonrpc.ID) CallID {
	switch value := id.Raw().(type) {
	case string:
		return CallID{
			IsSet:    true,
			IsString: true,
			Str:      value,
			Num:      0,
		}
	case int64:
		return CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      value,
		}
	default:
		return CallID{}
	}
}

// toJSONRPCID converts a comparable CallID back to an SDK JSON-RPC ID without losing numeric precision or type.
func toJSONRPCID(id CallID) (jsonrpc.ID, error) {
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

// fromJSONRPCMessage translates an inbound stdio JSON-RPC message into an untagged Frame.
func fromJSONRPCMessage(msg jsonrpc.Message) (Frame, error) {
	switch typed := msg.(type) {
	case *jsonrpc.Request:
		kind := FrameNotification
		if typed.IsCall() {
			kind = FrameCall
		}
		return Frame{
			Kind:   kind,
			ID:     fromJSONRPCID(typed.ID),
			Method: typed.Method,
			Params: typed.Params,
			Result: nil,
			RPC:    mo.None[RPCError](),
		}, nil
	case *jsonrpc.Response:
		var rpcOpt mo.Option[RPCError]
		if typed.Error != nil {
			if rpc, ok := errors.AsType[*jsonrpc.Error](typed.Error); ok {
				rpcOpt = mo.Some(RPCError{
					Code:    rpc.Code,
					Message: rpc.Message,
					Data:    rpc.Data,
				})
			} else {
				rpcOpt = mo.Some(RPCError{
					Code:    transportErrorCode,
					Message: typed.Error.Error(),
					Data:    nil,
				})
			}
		}
		return Frame{
			Kind:   FrameResponse,
			ID:     fromJSONRPCID(typed.ID),
			Method: "",
			Params: nil,
			Result: typed.Result,
			RPC:    rpcOpt,
		}, nil
	default:
		return Frame{}, fmt.Errorf("unsupported JSON-RPC message type %T", msg)
	}
}

// toJSONRPCMessage translates an unsolicited daemon Frame back into an SDK JSON-RPC message for stdio output.
func toJSONRPCMessage(frame Frame) (jsonrpc.Message, error) {
	id, err := toJSONRPCID(frame.ID)
	if err != nil {
		return nil, err
	}
	switch frame.Kind {
	case FrameCall, FrameNotification:
		return &jsonrpc.Request{
			ID:     id,
			Method: frame.Method,
			Params: frame.Params,
			Extra:  nil,
		}, nil
	case FrameResponse:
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
		return nil, fmt.Errorf("unsupported server frame kind %d", frame.Kind)
	}
}
