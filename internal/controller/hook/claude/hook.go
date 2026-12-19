package claude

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
	// sourceStartup indicates a newly started Claude Code session.
	sourceStartup = "startup"

	// sourceClear indicates a cleared Claude Code session.
	sourceClear = "clear"

	// sourceFork indicates a forked Claude Code session with a new session_id.
	sourceFork = "fork"

	// sourceCompact indicates a SessionStart event emitted immediately after context compaction.
	sourceCompact = "compact"

	// sourceResume indicates a resumed Claude Code session.
	sourceResume = "resume"

	// hookEventSessionStart is Claude Code's hookEventName value for SessionStart hookSpecificOutput replies.
	hookEventSessionStart = "SessionStart"

	// subfleetToolPrefix identifies Claude Code MCP tool names belonging to the subfleet server.
	subfleetToolPrefix = "mcp__" + client.SubfleetServerKey + "__"

	// subfleetInitTool is the Claude Code MCP tool name for subfleet init.
	subfleetInitTool = subfleetToolPrefix + "init"
)

// sessionStartInput decodes Claude Code's SessionStart stdin JSON payload.
type sessionStartInput struct {
	// SessionID identifies the Claude Code session.
	SessionID string `json:"session_id"`
	// CWD is the session's working directory reported by Claude Code.
	CWD string `json:"cwd"`
	// Source classifies the SessionStart trigger (startup, clear, fork, compact, or resume).
	Source string `json:"source"`
}

// postToolInput decodes Claude Code's PostToolUse stdin JSON payload.
type postToolInput struct {
	// SessionID identifies the Claude Code session executing the tool.
	SessionID string `json:"session_id"`
	// AgentID identifies a built-in Claude Code subagent when non-empty.
	AgentID string `json:"agent_id"`
	// ToolName is the invoked tool name (for example, mcp__subfleet__init).
	ToolName string `json:"tool_name"`
	// ToolInput holds the raw JSON input arguments passed to the tool.
	ToolInput jsontext.Value `json:"tool_input"`
	// ToolResponse holds the raw JSON response returned by the tool.
	ToolResponse jsontext.Value `json:"tool_response"`
}

// sessionStartReply is Claude Code's SessionStart hook response envelope.
type sessionStartReply struct {
	// HookSpecificOutput wraps the event-scoped payload expected by Claude Code.
	HookSpecificOutput sessionStartOutput `json:"hookSpecificOutput"`
}

// sessionStartOutput carries additionalContext injected into Claude Code's next turn.
type sessionStartOutput struct {
	// HookEventName echoes the Claude Code event name ("SessionStart").
	HookEventName string `json:"hookEventName"`
	// AdditionalContext is the context string injected into the next model turn.
	AdditionalContext string `json:"additionalContext"`
}

// handleSessionStart dispatches startup/clear/fork and compact/resume events for Claude Code SessionStart hooks.
func handleSessionStart(ctx context.Context, runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[sessionStartInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" || runner == nil {
		return nil, nil
	}
	cwd := strings.TrimSpace(input.CWD)
	source := strings.TrimSpace(input.Source)

	var msg string
	switch source {
	case sourceStartup, sourceClear, sourceFork:
		msg, err = runner.SessionStart(ctx, hook.SessionStartInput{
			InheritsInstructions: false,
			IncludeInstructions:  false,
			ConversationID:       sessionID,
			CWD:                  cwd,
			BoundSession:         env.BoundSession,
			ManagedByHooks:       env.ManagedByHooks,
			CheckpointSource:     "",
		})
	case sourceCompact, sourceResume:
		msg, err = runner.Restore(ctx, hook.RestoreInput{
			RetainsInstructions: false,
			IncludeInstructions: false,
			ConversationID:      sessionID,
			CWD:                 cwd,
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

// handlePostTool captures orchestrator_token from Subfleet MCP tool calls in main sessions and persists it via runner.
func handlePostTool(runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[postToolInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" || strings.TrimSpace(input.AgentID) != "" || runner == nil {
		return nil, nil
	}
	if payloads := extractPostToolPayloads(input); len(payloads) > 0 {
		if token := hook.ExtractOrchestratorToken(payloads...); token != "" {
			_ = runner.RecordToken(sessionID, token)
		}
	}
	return nil, nil
}

// extractPostToolPayloads returns ordered candidate JSON payloads for Subfleet MCP tool calls.
func extractPostToolPayloads(input postToolInput) [][]byte {
	toolName := strings.TrimSpace(input.ToolName)
	if !strings.HasPrefix(toolName, subfleetToolPrefix) {
		return nil
	}
	if toolName == subfleetInitTool {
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

// marshalSessionStartReply encodes Claude Code's SessionStart hookSpecificOutput response envelope.
func marshalSessionStartReply(msg string) ([]byte, error) {
	return json.Marshal(sessionStartReply{
		HookSpecificOutput: sessionStartOutput{
			HookEventName:     hookEventSessionStart,
			AdditionalContext: msg,
		},
	})
}
