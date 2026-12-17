package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/hook"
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
			RetainsInstructions:    input.Source == sourceResume,
			IncludeInstructions:    true,
			ConversationID:         input.SessionID,
			CWD:                    input.CWD,
			BoundSession:           env.BoundSession,
			ManagedByHooks:         env.ManagedByHooks,
			RequireCheckpoint:      false,
			CheckpointSource:       "",
			FallbackToSessionStart: true,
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
