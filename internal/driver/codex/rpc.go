package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"syscall"
	"time"
)

const (
	initialize    = "initialize"     // initialize begins app-server negotiation.
	initialized   = "initialized"    // initialized confirms negotiation.
	threadStart   = "thread/start"   // threadStart acquires a new conversation.
	threadResume  = "thread/resume"  // threadResume reopens a saved conversation.
	turnStart     = "turn/start"     // turnStart submits to an idle conversation.
	turnSteer     = "turn/steer"     // turnSteer submits to the identified active turn.
	turnInterrupt = "turn/interrupt" // turnInterrupt requests cancellation of the identified turn.
	rpcVersion    = "2.0"            // rpcVersion identifies JSON-RPC envelopes.
	rpcTimeout    = 30 * time.Second // rpcTimeout bounds native operations independently of MCP wait.
	maxRPCFrame   = 16 << 20         // maxRPCFrame bounds one incoming JSON line.
)

const (
	rpcVersionKey   = "jsonrpc"  // rpcVersionKey names the protocol version in JSON-RPC envelopes.
	rpcMethodKey    = "method"   // rpcMethodKey names the method in JSON-RPC envelopes.
	nativeThreadKey = "threadId" // nativeThreadKey names a Codex request's thread identity.
	nativeTypeKey   = "type"     // nativeTypeKey discriminates Codex payload variants.
)

// envelope distinguishes notifications, responses and server requests without losing their JSON data.
type envelope struct {
	Version string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Method  string         `json:"method"`
	Params  jsontext.Value `json:"params"`
	Result  jsontext.Value `json:"result"`
	Error   jsontext.Value `json:"error"`
}

// rpcError preserves the native message, code and optional error data.
type rpcError struct {
	Code    *int           `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data"`
}

// Error returns the original RPC diagnosis and its structured details.
func (e rpcError) Error() string {
	msg := e.Message
	if len(e.Data) != 0 && e.Data.Kind() != 'n' {
		msg += "\n" + string(e.Data)
	}
	const rpcErrorFormat = "JSON-RPC error %d: %s"
	return fmt.Sprintf(rpcErrorFormat, *e.Code, msg)
}

// response validates a correlated reply before distinguishing refusal from uncertain delivery.
func (e envelope) response(method string) (jsontext.Value, error) {
	if len(e.Error) != 0 && e.Error.Kind() != 'n' {
		var complaint rpcError
		if err := json.Unmarshal(e.Error, &complaint); err != nil {
			return nil, fmt.Errorf("invalid Codex %s error %s: %w", method, e.Error, err)
		}
		if complaint.Code == nil || complaint.Message == "" || len(e.Result) != 0 {
			return nil, fmt.Errorf("invalid Codex %s error: %s", method, e.Error)
		}
		return nil, fmt.Errorf("request Codex %s: %w", method, complaint)
	}
	if e.Result.Kind() != '{' {
		return nil, fmt.Errorf("invalid Codex %s result: expected an object, got %q", method, e.Result)
	}
	return e.Result, nil
}

// call sends one native request and consumes frames in wire order until its matching response.
func (s *protocol) call(
	ctx context.Context, method string, params any, observe func(envelope) error,
) (jsontext.Value, error) {
	s.nextID++
	id := s.nextID
	request := map[string]any{rpcVersionKey: rpcVersion, "id": id, rpcMethodKey: method, "params": params}
	if err := s.writeFrame(ctx, method, request, observe); err != nil {
		return nil, err
	}
	idText := strconv.FormatUint(id, 10)
	for {
		frame, err := s.receive(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("await Codex %s response: %w", method, err)
		}
		if frame.Method == "" && string(frame.ID) == idText {
			return frame.response(method)
		}
		if dispatchErr := s.dispatch(ctx, frame, observe); dispatchErr != nil {
			return nil, dispatchErr
		}
	}
}

// writeFrame keeps final stdout evidence and the write cause together after a broken command pipe.
func (s *protocol) writeFrame(ctx context.Context, method string, record any, observe func(envelope) error) error {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	cause := s.write(ctx, method, record)
	if !errors.Is(cause, syscall.EPIPE) {
		return cause
	}
	for {
		frame, err := s.receive(ctx, cause)
		if err != nil {
			return err
		}
		if frame.Method != "" && len(frame.ID) == 0 {
			if observeErr := observe(frame); observeErr != nil {
				return errors.Join(cause, observeErr)
			}
		}
	}
}

// write sends a JSON line on the command pipe within the operation's context.
func (s *protocol) write(ctx context.Context, method string, record any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode Codex %s: %w", method, err)
	}
	pipe := s.handle.process.Input
	until, _ := ctx.Deadline()
	if deadlineErr := pipe.SetWriteDeadline(until); deadlineErr != nil {
		return fmt.Errorf("set Codex %s write deadline: %w", method, deadlineErr)
	}
	done := make(chan struct{})
	cancelWrite := context.AfterFunc(ctx, func() {
		_ = pipe.SetWriteDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !cancelWrite() {
			<-done
		}
	}()
	if _, writeErr := pipe.Write(append(data, '\n')); writeErr != nil {
		return fmt.Errorf("write Codex %s: %w", method, errors.Join(writeErr, ctx.Err()))
	}
	return nil
}

// dispatch handles native requests and forwards only notifications to the observation owner.
func (s *protocol) dispatch(ctx context.Context, frame envelope, observe func(envelope) error) error {
	if frame.Method == "" {
		return nil
	}
	if len(frame.ID) == 0 {
		return observe(frame)
	}
	if kind := frame.ID.Kind(); kind == jsontext.KindNumber || kind == jsontext.KindString {
		reply := serverReply(frame.Method)
		reply[rpcVersionKey], reply["id"] = rpcVersion, frame.ID
		return s.writeFrame(ctx, frame.Method, reply, observe)
	}
	return nil
}

// serverReply declines native requests that need an interactive caller.
func serverReply(method string) map[string]any {
	const (
		decision, decline, resultKey = "decision", "decline", "result"
		commandApproval              = "item/commandExecution/requestApproval"
		fileApproval                 = "item/fileChange/requestApproval"
		permissionsApproval          = "item/permissions/requestApproval"
		requestUserInput             = "item/tool/requestUserInput"
		requestElicitation           = "mcpServer/elicitation/request"
		legacyCommandApproval        = "execCommandApproval"
		legacyFileApproval           = "applyPatchApproval"
		dynamicToolCall              = "item/tool/call"
		dynamicToolText              = "inputText"
		abortDecision                = "abort"
		interactiveUnsupported       = -32000
		methodNotFound               = -32601
		inputUnsupported             = "Interactive user input is unsupported in non-interactive Subfleet sessions"
		dynamicToolUnsupported       = "Dynamic tool calls are unsupported in non-interactive Subfleet sessions"
		unknownMethod                = "Unsupported Codex server request: "
	)
	result := func(payload any) map[string]any { return map[string]any{resultKey: payload} }
	refuse := func(code int, message string) map[string]any {
		return map[string]any{"error": map[string]any{"code": code, "message": message}}
	}
	switch method {
	case commandApproval, fileApproval:
		return result(map[string]any{decision: decline})
	case permissionsApproval:
		return result(struct {
			Permissions map[string]any `json:"permissions"`
		}{Permissions: map[string]any{}})
	case requestUserInput:
		return refuse(interactiveUnsupported, inputUnsupported)
	case requestElicitation:
		return result(map[string]any{"action": decline})
	case legacyCommandApproval, legacyFileApproval:
		return result(map[string]any{decision: abortDecision})
	case dynamicToolCall:
		return result(map[string]any{"success": false, "contentItems": []map[string]string{
			{
				nativeTypeKey: dynamicToolText,
				"text":        dynamicToolUnsupported,
			},
		}})
	default:
		return refuse(methodNotFound, unknownMethod+method)
	}
}
