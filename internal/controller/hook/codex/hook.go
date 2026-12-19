package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/pkg/codexpolicy"
)

const (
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

	// hookEventPreToolUse is Codex's hookEventName value for PreToolUse hookSpecificOutput replies.
	hookEventPreToolUse = "PreToolUse"

	// permissionDecisionDeny instructs Codex to block a tool call before execution.
	permissionDecisionDeny = "deny"

	// asyncUserToolDenyReason explains to delegated Codex subagents why async user-messaging tools are denied.
	asyncUserToolDenyReason = "Async user-messaging tools are unsupported in non-interactive Subfleet sessions. " +
		"Return questions, blockers, or findings in your final response to the caller."

	// subfleetToolPrefix identifies Codex MCP tool names belonging to the subfleet server.
	subfleetToolPrefix = "mcp__subfleet__"

	// subfleetInitTool is the Codex MCP tool name for subfleet init.
	subfleetInitTool = "mcp__subfleet__init"
)

// sessionStartInput decodes Codex's SessionStart stdin JSON payload.
type sessionStartInput struct {
	// SessionID identifies the Codex session.
	SessionID string `json:"session_id"`
	// CWD is the session's working directory reported by Codex.
	CWD string `json:"cwd"`
	// Source classifies the SessionStart trigger (startup, clear, fork, compact, or resume).
	Source string `json:"source"`
}

// postToolInput decodes Codex's PostToolUse stdin JSON payload.
type postToolInput struct {
	// SessionID identifies the Codex session executing the tool.
	SessionID string `json:"session_id"`
	// ToolName is the invoked tool name (for example, mcp__subfleet__init).
	ToolName string `json:"tool_name"`
	// ToolInput holds the raw JSON input arguments passed to the tool.
	ToolInput jsontext.Value `json:"tool_input"`
	// ToolResponse holds the raw JSON response returned by the tool.
	ToolResponse jsontext.Value `json:"tool_response"`
}

// preToolInput decodes Codex's PreToolUse stdin JSON payload.
type preToolInput struct {
	// ToolName is the tool Codex is about to invoke.
	ToolName string `json:"tool_name"`
}

// sessionStartReply is Codex's SessionStart hook response envelope.
type sessionStartReply struct {
	// HookSpecificOutput wraps the event-scoped payload expected by Codex.
	HookSpecificOutput sessionStartOutput `json:"hookSpecificOutput"`
}

// sessionStartOutput carries additionalContext injected into Codex's next turn.
type sessionStartOutput struct {
	// HookEventName echoes the Codex event name ("SessionStart").
	HookEventName string `json:"hookEventName"`
	// AdditionalContext is the context string injected into the next model turn.
	AdditionalContext string `json:"additionalContext"`
}

// preToolReply is Codex's PreToolUse hook response envelope.
type preToolReply struct {
	// HookSpecificOutput wraps the PreToolUse permission decision payload.
	HookSpecificOutput preToolOutput `json:"hookSpecificOutput"`
}

// preToolOutput carries a PreToolUse permission decision and reason.
type preToolOutput struct {
	// HookEventName echoes the Codex event name ("PreToolUse").
	HookEventName string `json:"hookEventName"`
	// PermissionDecision instructs Codex whether to allow or deny the tool call.
	PermissionDecision string `json:"permissionDecision"`
	// PermissionDecisionReason explains the permission decision to the agent.
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

// handleSessionStart dispatches startup/clear/fork and compact/resume events for Codex SessionStart hooks.
func handleSessionStart(ctx context.Context, runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[sessionStartInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	if runner == nil {
		return nil, nil
	}

	var msg string
	switch input.Source {
	case sourceStartup, sourceClear, sourceFork:
		msg, err = runner.SessionStart(ctx, hook.SessionStartInput{
			InheritsInstructions: input.Source == sourceFork,
			IncludeInstructions:  true,
			ConversationID:       input.SessionID,
			CWD:                  input.CWD,
			BoundSession:         env.BoundSession,
			ManagedByHooks:       env.ManagedByHooks,
			CheckpointSource:     "",
		})
	case sourceCompact, sourceResume:
		msg, err = runner.Restore(ctx, hook.RestoreInput{
			RetainsInstructions: input.Source == sourceResume,
			IncludeInstructions: true,
			ConversationID:      input.SessionID,
			CWD:                 input.CWD,
			BoundSession:        env.BoundSession,
			ManagedByHooks:      env.ManagedByHooks,
			RequireCheckpoint:   false,
			CheckpointSource:    "",
		})
	default:
		return nil, nil
	}
	if err != nil || msg == "" {
		return nil, err
	}
	return marshalSessionStartReply(msg)
}

// handlePostTool captures orchestrator_token from Subfleet MCP tool calls and delegates persistence to runner.
func handlePostTool(runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[postToolInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	if input.SessionID == "" || runner == nil {
		return nil, nil
	}
	if payloads := extractPostToolPayloads(input); len(payloads) > 0 {
		if token := hook.ExtractOrchestratorToken(payloads...); token != "" {
			_ = runner.RecordToken(input.SessionID, token)
		}
	}
	return nil, nil
}

// handlePreTool denies Codex async user-messaging tools inside delegated Subfleet sessions.
func handlePreTool(env hook.Env) ([]byte, error) {
	input, err := readHookJSON[preToolInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	sessionID, hasSession := env.BoundSession.Get()
	if !hasSession || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	if !codexpolicy.IsBlocked(input.ToolName) {
		return nil, nil
	}
	return marshalPreToolDenyReply(asyncUserToolDenyReason)
}

// extractPostToolPayloads returns ordered candidate JSON payloads for Subfleet MCP tool calls.
func extractPostToolPayloads(input postToolInput) [][]byte {
	if !strings.HasPrefix(input.ToolName, subfleetToolPrefix) {
		return nil
	}
	if input.ToolName == subfleetInitTool {
		return [][]byte{input.ToolInput, input.ToolResponse}
	}
	return [][]byte{input.ToolInput}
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

// marshalPreToolDenyReply encodes Codex's PreToolUse deny hookSpecificOutput response envelope.
func marshalPreToolDenyReply(reason string) ([]byte, error) {
	return json.Marshal(preToolReply{
		HookSpecificOutput: preToolOutput{
			HookEventName:            hookEventPreToolUse,
			PermissionDecision:       permissionDecisionDeny,
			PermissionDecisionReason: reason,
		},
	})
}
