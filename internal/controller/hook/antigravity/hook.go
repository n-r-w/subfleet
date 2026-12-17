package antigravity

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/domain/client"
)

const (
	// eagerSubfleetPrefix identifies eager Antigravity tool names for the subfleet MCP server.
	eagerSubfleetPrefix = "mcp_subfleet_"

	// lazyMCPToolName is Antigravity's generic wrapper for lazy MCP tool calls.
	lazyMCPToolName = "call_mcp_tool"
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
func handleSessionStart(ctx context.Context, runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookInput(env.Stdin)
	if err != nil {
		return nil, err
	}
	if runner == nil {
		return nil, nil
	}
	msg, err := runner.SessionStart(ctx, hook.SessionStartInput{
		InheritsInstructions: false,
		IncludeInstructions:  false,
		ConversationID:       input.ConversationID,
		CWD:                  input.CWD,
		BoundSession:         env.BoundSession,
		ManagedByHooks:       env.ManagedByHooks,
		CheckpointSource:     input.TranscriptPath,
	})
	if err != nil || msg == "" {
		return nil, err
	}
	return marshalInjectSystemMessage(msg)
}

// handlePostTool extracts orchestrator_token from Subfleet MCP tool args or init results.
func handlePostTool(runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookInput(env.Stdin)
	if err != nil {
		return nil, err
	}
	if input.ConversationID == "" || input.ToolCall == nil || runner == nil {
		return nil, nil
	}
	toolArgs, ok := extractSubfleetToolArgs(input.ToolCall)
	if !ok {
		return nil, nil
	}
	token := hook.ExtractOrchestratorToken(
		toolArgs,
		input.ToolCall.Result,
		input.ToolCall.Response,
		input.ToolCall.Output,
		input.ToolResponse,
		input.ToolResult,
		input.Result,
		input.Response,
	)
	if token != "" {
		_ = runner.RecordToken(input.ConversationID, token)
	}
	return nil, nil
}

// handlePreInvocation detects new transcript checkpoints and restores live Subfleet state.
func handlePreInvocation(ctx context.Context, runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookInput(env.Stdin)
	if err != nil || input.TranscriptPath == "" || runner == nil {
		return nil, err
	}
	msg, err := runner.Restore(ctx, hook.RestoreInput{
		RetainsInstructions:    false,
		IncludeInstructions:    false,
		ConversationID:         input.ConversationID,
		CWD:                    input.CWD,
		BoundSession:           env.BoundSession,
		ManagedByHooks:         env.ManagedByHooks,
		RequireCheckpoint:      true,
		CheckpointSource:       input.TranscriptPath,
		FallbackToSessionStart: false,
	})
	if err != nil || msg == "" {
		return nil, err
	}
	return marshalInjectSystemMessage(msg)
}

// readHookInput reads and decodes the bounded Antigravity hook JSON payload from stdin.
func readHookInput(r io.Reader) (hookInput, error) {
	if r == nil {
		return hookInput{}, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, hook.MaxHookPayload))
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
	if server != client.SubfleetServerKey {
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
