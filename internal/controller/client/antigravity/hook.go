package antigravity

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/client"
)

const (
	// EventSessionStart initializes Subfleet context when an Antigravity conversation starts.
	EventSessionStart = "session-start"

	// EventPostTool captures orchestrator_token from manual Subfleet MCP tool calls as a fallback.
	EventPostTool = "post-tool"

	// EventPreInvocation re-injects Subfleet state after Antigravity compacts a transcript.
	EventPreInvocation = "pre-invocation"

	// eagerSubfleetPrefix identifies eager Antigravity tool names for the subfleet MCP server.
	eagerSubfleetPrefix = "mcp_subfleet_"

	// lazyMCPToolName is Antigravity's generic wrapper for lazy MCP tool calls.
	lazyMCPToolName = "call_mcp_tool"

	// orchestratorTokenKey is the JSON field carrying a Subfleet bearer token.
	orchestratorTokenKey = "orchestrator_token"

	// maxHookPayload bounds stdin read from Antigravity hook invocations.
	maxHookPayload = 4 << 20
)

// hookInput decodes the Antigravity hook stdin payload across supported events.
type hookInput struct {
	ConversationID string           `json:"conversationId"`
	CWD            string           `json:"cwd"`
	TranscriptPath string           `json:"transcriptPath"`
	ToolCall       *toolCallPayload `json:"toolCall"`
	ToolResponse   jsontext.Value   `json:"toolResponse"`
	ToolResult     jsontext.Value   `json:"toolResult"`
	Result         jsontext.Value   `json:"result"`
	Response       jsontext.Value   `json:"response"`
}

// toolCallPayload captures Antigravity's PostToolUse toolCall object.
type toolCallPayload struct {
	Name     string         `json:"name"`
	Args     jsontext.Value `json:"args"`
	Result   jsontext.Value `json:"result"`
	Response jsontext.Value `json:"response"`
	Output   jsontext.Value `json:"output"`
}

// lazyToolArgs decodes the arguments of Antigravity's call_mcp_tool wrapper.
type lazyToolArgs struct {
	ServerName  string         `json:"ServerName"`
	ServerNameS string         `json:"server_name"`
	ToolName    string         `json:"ToolName"`
	ToolNameS   string         `json:"tool_name"`
	Arguments   jsontext.Value `json:"Arguments"`
	ArgumentsS  jsontext.Value `json:"arguments"`
}

// injectReply is Antigravity's hook response envelope for injecting a system message.
type injectReply struct {
	InjectSteps []injectStep `json:"injectSteps"`
}

// injectStep wraps one injected step in Antigravity's hook response.
type injectStep struct {
	SystemMessage systemMessageStep `json:"systemMessage"`
}

// systemMessageStep carries the injected system message text.
type systemMessageStep struct {
	SystemMessage string `json:"systemMessage"`
}

// handleSessionStart initializes the orchestrator on session start and injects compact startup context.
func handleSessionStart(ctx context.Context, env client.HookEnv) ([]byte, error) {
	input, err := readHookInput(env.Stdin)
	if err != nil {
		return nil, err
	}
	if env.Daemon == nil {
		return nil, nil
	}
	var sessionID *string
	if id, ok := env.BoundSession.Get(); ok {
		sessionID = &id
	}
	var cwd *string
	if trimmed := strings.TrimSpace(input.CWD); trimmed != "" {
		cwd = &trimmed
	}
	resp, err := env.Daemon.SessionStart(ctx, operator.HookSessionStartRequest{
		SessionId: sessionID,
		Cwd:       cwd,
	})
	if err != nil {
		return nil, err
	}
	if resp.OrchestratorToken != nil && *resp.OrchestratorToken != "" && input.ConversationID != "" &&
		env.Store != nil {
		_ = env.Store.SaveSessionStart(input.ConversationID, *resp.OrchestratorToken)
	}
	msg := client.FormatSessionStart(client.FormatOptions{
		WorkflowTakesToken: !env.BoundSession.IsPresent(),
		ManagedByHooks:     env.ManagedByHooks,
	}, resp)
	if msg == "" {
		return nil, nil
	}
	return marshalInjectSystemMessage(msg)
}

// handlePostTool extracts orchestrator_token from Subfleet MCP tool args or init results.
func handlePostTool(env client.HookEnv) ([]byte, error) {
	input, err := readHookInput(env.Stdin)
	if err != nil {
		return nil, err
	}
	if input.ConversationID == "" || input.ToolCall == nil || env.Store == nil {
		return nil, nil
	}
	toolArgs, ok := extractSubfleetToolArgs(input.ToolCall)
	if !ok {
		return nil, nil
	}
	token := extractTokenFromJSON(toolArgs)
	if token == "" {
		token = firstToken(
			input.ToolCall.Result,
			input.ToolCall.Response,
			input.ToolCall.Output,
			input.ToolResponse,
			input.ToolResult,
			input.Result,
			input.Response,
		)
	}
	if token != "" {
		_ = env.Store.UpdateToken(input.ConversationID, token)
	}
	return nil, nil
}

// handlePreInvocation detects new transcript checkpoints and restores live Subfleet state.
func handlePreInvocation(ctx context.Context, env client.HookEnv) ([]byte, error) {
	input, err := readHookInput(env.Stdin)
	if err != nil || input.TranscriptPath == "" {
		return nil, err
	}
	latestStep, found, err := latestCheckpointStep(input.TranscriptPath)
	if err != nil || !found {
		return nil, err
	}
	state := loadConversationState(env.Store, input.ConversationID)
	if latestStep <= state.LastCheckpointStep || env.Daemon == nil {
		return nil, nil
	}
	resp, err := env.Daemon.Restore(ctx, buildRestoreRequest(env.BoundSession, state.OrchestratorToken))
	if err != nil {
		return nil, err
	}
	if env.Store != nil && input.ConversationID != "" {
		_ = env.Store.SetCheckpoint(input.ConversationID, latestStep)
	}
	msg := client.FormatRestore(client.FormatOptions{
		WorkflowTakesToken: !env.BoundSession.IsPresent(),
		ManagedByHooks:     env.ManagedByHooks,
	}, resp)
	if msg == "" {
		return nil, nil
	}
	return marshalInjectSystemMessage(msg)
}

// loadConversationState reads saved hook state or returns a default NoCheckpoint state.
func loadConversationState(store *client.StateStore, conversationID string) client.ConversationState {
	if store != nil && conversationID != "" {
		if loaded, err := store.Load(conversationID); err == nil {
			return loaded
		}
	}
	return client.ConversationState{
		OrchestratorToken:  "",
		LastCheckpointStep: client.NoCheckpoint,
		UpdatedAt:          client.ConversationState{}.UpdatedAt,
	}
}

// buildRestoreRequest converts optional session and token values into the API request body.
func buildRestoreRequest(boundSession interface{ Get() (string, bool) }, token string) operator.HookRestoreRequest {
	var sessionID *string
	if id, ok := boundSession.Get(); ok {
		sessionID = &id
	}
	var tokenPtr *string
	if token != "" {
		t := token
		tokenPtr = &t
	}
	return operator.HookRestoreRequest{
		SessionId:         sessionID,
		OrchestratorToken: tokenPtr,
	}
}

// readHookInput reads and decodes the bounded Antigravity hook JSON payload from stdin.
func readHookInput(r io.Reader) (hookInput, error) {
	if r == nil {
		return hookInput{}, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, maxHookPayload))
	if err != nil {
		return hookInput{}, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return hookInput{}, nil
	}
	var input hookInput
	if unmarshalErr := json.Unmarshal(data, &input); unmarshalErr != nil {
		return hookInput{}, unmarshalErr
	}
	return input, nil
}

// extractSubfleetToolArgs returns the Subfleet tool arguments for eager and lazy calls.
func extractSubfleetToolArgs(call *toolCallPayload) (jsontext.Value, bool) {
	if strings.HasPrefix(call.Name, eagerSubfleetPrefix) {
		return call.Args, true
	}
	if call.Name != lazyMCPToolName {
		return nil, false
	}
	var lazy lazyToolArgs
	if err := unmarshalPossiblyQuoted(call.Args, &lazy); err != nil {
		return nil, false
	}
	server := lazy.ServerName
	if server == "" {
		server = lazy.ServerNameS
	}
	if server != subfleetKey {
		return nil, false
	}
	if len(lazy.Arguments) > 0 {
		return lazy.Arguments, true
	}
	return lazy.ArgumentsS, true
}

// unmarshalPossiblyQuoted decodes either a JSON object or a JSON-encoded string containing one.
func unmarshalPossiblyQuoted(raw jsontext.Value, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err == nil {
		return nil
	}
	var encoded string
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return err
	}
	return json.Unmarshal([]byte(encoded), dst)
}

// firstToken scans candidate JSON payloads in order and returns the first non-empty orchestrator_token.
func firstToken(values ...jsontext.Value) string {
	for _, raw := range values {
		if token := extractTokenFromJSON(raw); token != "" {
			return token
		}
	}
	return ""
}

// extractTokenFromJSON recursively searches JSON objects, arrays, and embedded JSON strings for orchestrator_token.
func extractTokenFromJSON(raw jsontext.Value) string {
	const maxDepth = 6
	return extractTokenDepth(raw, maxDepth)
}

// extractTokenDepth bounds recursion when inspecting nested MCP tool payloads.
func extractTokenDepth(raw jsontext.Value, depth int) string {
	if depth <= 0 || len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	switch trimmed[0] {
	case '{':
		return extractTokenFromObject(raw, depth)
	case '[':
		return extractTokenFromArray(raw, depth)
	case '"':
		return extractTokenFromString(raw, depth)
	default:
		return ""
	}
}

// extractTokenFromObject inspects a JSON object for orchestrator_token or nested values.
func extractTokenFromObject(raw jsontext.Value, depth int) string {
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if tokRaw, ok := obj[orchestratorTokenKey]; ok {
		var tok string
		if err := json.Unmarshal(tokRaw, &tok); err == nil && strings.TrimSpace(tok) != "" {
			return strings.TrimSpace(tok)
		}
	}
	for _, v := range obj {
		if tok := extractTokenDepth(v, depth-1); tok != "" {
			return tok
		}
	}
	return ""
}

// extractTokenFromArray inspects each element of a JSON array for orchestrator_token.
func extractTokenFromArray(raw jsontext.Value, depth int) string {
	var arr []jsontext.Value
	if err := json.Unmarshal(raw, &arr); err != nil {
		return ""
	}
	for _, elem := range arr {
		if tok := extractTokenDepth(elem, depth-1); tok != "" {
			return tok
		}
	}
	return ""
}

// extractTokenFromString decodes a JSON string containing embedded JSON and searches it for orchestrator_token.
func extractTokenFromString(raw jsontext.Value, depth int) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return extractTokenDepth(jsontext.Value(s), depth-1)
	}
	return ""
}

// marshalInjectSystemMessage encodes Antigravity's injectSteps response envelope.
func marshalInjectSystemMessage(msg string) ([]byte, error) {
	return json.Marshal(injectReply{
		InjectSteps: []injectStep{
			{
				SystemMessage: systemMessageStep{
					SystemMessage: msg,
				},
			},
		},
	})
}
