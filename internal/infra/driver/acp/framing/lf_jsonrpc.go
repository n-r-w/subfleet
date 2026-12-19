// Package framing owns LF-delimited JSON-RPC 2.0 wire types and helpers for ACP.
package framing

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

// ACP JSON-RPC 2.0 method names.
const (
	MethodInitialize          = "initialize"
	MethodSessionNew          = "session/new"
	MethodSessionResume       = "session/resume"
	MethodSessionLoad         = "session/load"
	MethodSessionSetConfigOpt = "session/set_config_option"
	MethodSessionSetModel     = "session/set_model"
	MethodSessionSetMode      = "session/set_mode"
	MethodSessionPrompt       = "session/prompt"
	MethodSessionCancel       = "session/cancel"
	MethodSessionUpdate       = "session/update"
	MethodRequestPermission   = "session/request_permission"
)

// JSON-RPC 2.0 wire constants and default ACP timeouts.
const (
	RPCVersion            = "2.0"
	ProtocolVersion       = 1
	MaxRPCFrame           = 16 << 20
	MethodNotFoundCode    = -32601
	DefaultHandshakeLimit = 30 * time.Second
	DefaultSessionLimit   = 30 * time.Second
	DefaultCancelLimit    = 2 * time.Second
)

// ErrWriteFrame indicates that setting a write deadline or writing a frame to the peer pipe failed.
var ErrWriteFrame = errors.New("write ACP JSON-RPC frame")

// Envelope represents an incoming JSON-RPC 2.0 message on stdout.
type Envelope struct {
	// Version carries the JSON-RPC protocol version ("2.0").
	Version string `json:"jsonrpc"`
	// ID correlates requests and responses; absent or null for notifications.
	ID jsontext.Value `json:"id"`
	// Method names the RPC operation for requests and notifications.
	Method string `json:"method"`
	// Params carries raw JSON parameters for requests and notifications.
	Params jsontext.Value `json:"params"`
	// Result carries the raw JSON result object on success responses.
	Result jsontext.Value `json:"result"`
	// Error carries the raw JSON error object on failure responses.
	Error jsontext.Value `json:"error"`
}

// IsRequest reports whether the envelope is an incoming server-to-client RPC request.
func (e Envelope) IsRequest() bool {
	return e.Method != "" && len(e.ID) != 0 && e.ID.Kind() != jsontext.KindNull
}

// IsNotification reports whether the envelope is an incoming notification without an ID.
func (e Envelope) IsNotification() bool {
	return e.Method != "" && (len(e.ID) == 0 || e.ID.Kind() == jsontext.KindNull)
}

// IsResponse reports whether the envelope is a response correlated to a client request.
func (e Envelope) IsResponse() bool {
	return e.Method == "" && len(e.ID) != 0 && e.ID.Kind() != jsontext.KindNull
}

// RPCError preserves the native JSON-RPC error code, message, and optional data.
type RPCError struct {
	// Code is the numeric JSON-RPC error code.
	Code *int `json:"code"`
	// Message is the peer-provided error summary.
	Message string `json:"message"`
	// Data carries optional structured error details.
	Data jsontext.Value `json:"data"`
}

// Error returns the original JSON-RPC error diagnosis and its structured details.
func (e RPCError) Error() string {
	msg := e.Message
	if len(e.Data) != 0 && e.Data.Kind() != jsontext.KindNull {
		msg += "\n" + string(e.Data)
	}
	const rpcErrorFormat = "JSON-RPC error %d: %s"
	return fmt.Sprintf(rpcErrorFormat, *e.Code, msg)
}

// Response validates a correlated JSON-RPC response and returns its result object or error.
func (e Envelope) Response(method string) (jsontext.Value, error) {
	if len(e.Error) != 0 && e.Error.Kind() != jsontext.KindNull {
		var complaint RPCError
		if err := json.Unmarshal(e.Error, &complaint); err != nil {
			return nil, fmt.Errorf("invalid ACP %s error %s: %w", method, e.Error, err)
		}
		if complaint.Code == nil || complaint.Message == "" {
			return nil, fmt.Errorf("invalid ACP %s error: %s", method, e.Error)
		}
		return nil, fmt.Errorf("request ACP %s: %w", method, complaint)
	}
	if len(e.Result) == 0 || e.Result.Kind() == jsontext.KindNull {
		return jsontext.Value("{}"), nil
	}
	if e.Result.Kind() != jsontext.KindBeginObject {
		return nil, fmt.Errorf("invalid ACP %s result: expected object, got %q", method, e.Result)
	}
	return e.Result, nil
}

// IDMatches reports whether a JSON-RPC response ID matches an integer client request ID.
func IDMatches(raw jsontext.Value, expected int64) bool {
	if len(raw) == 0 {
		return false
	}
	var numeric int64
	if err := json.Unmarshal(raw, &numeric); err == nil {
		return numeric == expected
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text == strconv.FormatInt(expected, 10)
	}
	return false
}

// Request is an outgoing JSON-RPC 2.0 request frame.
type Request struct {
	// Version carries the JSON-RPC protocol version ("2.0").
	Version string `json:"jsonrpc"`
	// ID uniquely identifies the outgoing client request for response matching.
	ID int64 `json:"id"`
	// Method names the ACP RPC operation being invoked.
	Method string `json:"method"`
	// Params holds the request payload to marshal.
	Params any `json:"params"`
}

// Notification is an outgoing JSON-RPC 2.0 notification frame.
type Notification struct {
	// Version carries the JSON-RPC protocol version ("2.0").
	Version string `json:"jsonrpc"`
	// Method names the ACP notification being sent.
	Method string `json:"method"`
	// Params holds the notification payload to marshal.
	Params any `json:"params"`
}

// ResultResponse is an outgoing JSON-RPC 2.0 success reply to a server request.
type ResultResponse struct {
	// Version carries the JSON-RPC protocol version ("2.0").
	Version string `json:"jsonrpc"`
	// ID echoes the incoming server request ID verbatim.
	ID jsontext.Value `json:"id"`
	// Result holds the success reply payload to marshal.
	Result any `json:"result"`
}

// ErrorResponse is an outgoing JSON-RPC 2.0 error reply to a server request.
type ErrorResponse struct {
	// Version carries the JSON-RPC protocol version ("2.0").
	Version string `json:"jsonrpc"`
	// ID echoes the incoming server request ID verbatim.
	ID jsontext.Value `json:"id"`
	// Error carries the standard JSON-RPC error code and message.
	Error ErrorBody `json:"error"`
}

// ErrorBody carries the standard JSON-RPC 2.0 error object fields.
type ErrorBody struct {
	// Code is the numeric JSON-RPC error code.
	Code int `json:"code"`
	// Message describes the error condition.
	Message string `json:"message"`
}

// writeDeadliner matches pipe writers such as *os.File that support per-write deadlines.
type writeDeadliner interface {
	SetWriteDeadline(time.Time) error
}

// WriteFrame marshals and writes one LF-delimited JSON-RPC 2.0 frame bounded by ctx.
func WriteFrame(ctx context.Context, w io.Writer, msg any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("encode ACP JSON-RPC frame: %w", err)
	}
	data = append(data, '\n')
	if dw, ok := w.(writeDeadliner); ok {
		until, _ := ctx.Deadline()
		if deadlineErr := dw.SetWriteDeadline(until); deadlineErr != nil {
			return fmt.Errorf("%w: set write deadline: %w", ErrWriteFrame, deadlineErr)
		}
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			_ = dw.SetWriteDeadline(time.Now())
			close(done)
		})
		defer func() {
			if !stop() {
				<-done
			}
		}()
	}
	// Encoding a large prompt can outlast the grant. AfterFunc only interrupts a blocked write.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if _, writeErr := w.Write(data); writeErr != nil {
		return fmt.Errorf("%w: %w", ErrWriteFrame, errors.Join(writeErr, ctx.Err()))
	}
	return nil
}

// WriteRequest writes an outgoing JSON-RPC 2.0 request bounded by ctx.
func WriteRequest(ctx context.Context, w io.Writer, id int64, method string, params any) error {
	return WriteFrame(ctx, w, Request{
		Version: RPCVersion,
		ID:      id,
		Method:  method,
		Params:  params,
	})
}

// WriteNotification writes an outgoing JSON-RPC 2.0 notification bounded by ctx.
func WriteNotification(ctx context.Context, w io.Writer, method string, params any) error {
	return WriteFrame(ctx, w, Notification{
		Version: RPCVersion,
		Method:  method,
		Params:  params,
	})
}

// WriteResult writes an outgoing JSON-RPC 2.0 result reply bounded by ctx.
func WriteResult(ctx context.Context, w io.Writer, id jsontext.Value, result any) error {
	return WriteFrame(ctx, w, ResultResponse{
		Version: RPCVersion,
		ID:      id,
		Result:  result,
	})
}

// WriteError writes an outgoing JSON-RPC 2.0 error reply bounded by ctx.
func WriteError(ctx context.Context, w io.Writer, id jsontext.Value, code int, message string) error {
	return WriteFrame(ctx, w, ErrorResponse{
		Version: RPCVersion,
		ID:      id,
		Error: ErrorBody{
			Code:    code,
			Message: message,
		},
	})
}
