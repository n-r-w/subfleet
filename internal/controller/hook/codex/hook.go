package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/hook"
)

const (
	// EventSessionStart initializes or restores Subfleet context when a Codex session starts, compacts, or resumes.
	EventSessionStart = "session-start"

	// EventPostTool captures orchestrator_token from Subfleet MCP tool calls.
	EventPostTool = "post-tool"

	// sourceStartup indicates a newly started Codex session.
	sourceStartup = "startup"

	// sourceClear indicates a cleared Codex session.
	sourceClear = "clear"

	// sourceFork indicates a forked Codex session with a new session_id.
	sourceFork = "fork"

	// sourceCompact indicates a SessionStart event emitted immediately after context compaction.
	sourceCompact = "compact"

	// sourceResume indicates a resumed Codex session.
	sourceResume = "resume"

	// hookEventSessionStart is Codex's hookEventName value for SessionStart hookSpecificOutput replies.
	hookEventSessionStart = "SessionStart"

	// subfleetToolPrefix identifies Codex MCP tool names belonging to the subfleet server.
	subfleetToolPrefix = "mcp__subfleet__"

	// subfleetInitTool is the Codex MCP tool name for subfleet init.
	subfleetInitTool = "mcp__subfleet__init"
)

// sessionStartInput decodes Codex's SessionStart stdin JSON payload.
type sessionStartInput struct {
	SessionID string `json:"session_id"`
	CWD       string `json:"cwd"`
	Source    string `json:"source"`
}

// postToolInput decodes Codex's PostToolUse stdin JSON payload.
type postToolInput struct {
	SessionID    string         `json:"session_id"`
	ToolName     string         `json:"tool_name"`
	ToolInput    jsontext.Value `json:"tool_input"`
	ToolResponse jsontext.Value `json:"tool_response"`
}

// sessionStartReply is Codex's SessionStart hook response envelope.
type sessionStartReply struct {
	HookSpecificOutput sessionStartOutput `json:"hookSpecificOutput"`
}

// sessionStartOutput carries additionalContext injected into Codex's next turn.
type sessionStartOutput struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

// handleSessionStart dispatches startup/clear/fork and compact/resume events for Codex SessionStart hooks.
func handleSessionStart(ctx context.Context, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[sessionStartInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	if env.Daemon == nil {
		return nil, nil
	}

	var msg string
	switch input.Source {
	case sourceStartup, sourceClear, sourceFork:
		msg, err = runSessionStart(ctx, env, input)
	case sourceCompact, sourceResume:
		msg, err = runRestore(ctx, env, input)
	default:
		return nil, nil
	}
	if err != nil || msg == "" {
		return nil, err
	}
	return marshalSessionStartReply(msg)
}

// runSessionStart registers a new orchestrator or binds a delegated session and formats startup context.
func runSessionStart(ctx context.Context, env hook.Env, input sessionStartInput) (string, error) {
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
		return "", err
	}
	if resp.OrchestratorToken != nil && *resp.OrchestratorToken != "" && input.SessionID != "" && env.Store != nil {
		_ = env.Store.SaveSessionStart(input.SessionID, *resp.OrchestratorToken)
	}
	return hook.FormatSessionStart(hook.FormatOptions{
		WorkflowTakesToken: !env.BoundSession.IsPresent(),
		ManagedByHooks:     env.ManagedByHooks,
	}, resp), nil
}

// runRestore restores active Subfleet state after compaction or resume, falling back to SessionStart for top-level.
func runRestore(ctx context.Context, env hook.Env, input sessionStartInput) (string, error) {
	var token string
	if env.Store != nil && input.SessionID != "" {
		if loaded, err := env.Store.Load(input.SessionID); err == nil {
			token = loaded.OrchestratorToken
		}
	}

	var msg string
	if env.BoundSession.IsPresent() || token != "" {
		resp, err := env.Daemon.Restore(ctx, buildRestoreRequest(env.BoundSession, token))
		if err != nil {
			return "", err
		}
		msg = hook.FormatRestore(hook.FormatOptions{
			WorkflowTakesToken: !env.BoundSession.IsPresent(),
			ManagedByHooks:     env.ManagedByHooks,
		}, resp)
	}
	if !env.BoundSession.IsPresent() && msg == "" {
		return runSessionStart(ctx, env, input)
	}
	return msg, nil
}

// handlePostTool captures orchestrator_token from Subfleet MCP tool calls and persists it in StateStore.
func handlePostTool(env hook.Env) ([]byte, error) {
	input, err := readHookJSON[postToolInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	if input.SessionID == "" || env.Store == nil {
		return nil, nil
	}
	if token := extractPostToolToken(input); token != "" {
		_ = env.Store.UpdateToken(input.SessionID, token)
	}
	return nil, nil
}

// extractPostToolToken extracts orchestrator_token from Subfleet MCP tool inputs and init responses.
func extractPostToolToken(input postToolInput) string {
	if !strings.HasPrefix(input.ToolName, subfleetToolPrefix) {
		return ""
	}
	token := hook.ExtractOrchestratorToken(input.ToolInput)
	if token == "" && input.ToolName == subfleetInitTool {
		token = hook.ExtractOrchestratorToken(input.ToolResponse)
	}
	return token
}

// buildRestoreRequest converts optional bound session and saved token into the restore request payload.
func buildRestoreRequest(boundSession mo.Option[string], token string) operator.HookRestoreRequest {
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

// readHookJSON reads a bounded JSON payload from stdin and unmarshals it into T.
func readHookJSON[T any](r io.Reader) (T, error) {
	var zero T
	if r == nil {
		return zero, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, hook.MaxHookPayload))
	if err != nil {
		return zero, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return zero, nil
	}
	var dst T
	if unmarshalErr := json.Unmarshal(data, &dst); unmarshalErr != nil {
		return zero, unmarshalErr
	}
	return dst, nil
}

// marshalSessionStartReply encodes Codex's SessionStart hookSpecificOutput response envelope.
func marshalSessionStartReply(msg string) ([]byte, error) {
	return json.Marshal(sessionStartReply{
		HookSpecificOutput: sessionStartOutput{
			HookEventName:     hookEventSessionStart,
			AdditionalContext: msg,
		},
	})
}
