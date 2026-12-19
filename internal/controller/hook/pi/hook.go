package pi

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

const (
	// reasonStartup indicates a newly started Pi session.
	reasonStartup = "startup"

	// reasonNew indicates a fresh Pi session created with /new.
	reasonNew = "new"

	// reasonFork indicates a forked Pi session with a new session_id.
	reasonFork = "fork"

	// reasonResume indicates a resumed Pi session.
	reasonResume = "resume"

	// reasonReload indicates /reload inside an active uncompacted Pi session.
	reasonReload = "reload"

	// subfleetToolPrefix identifies Pi MCP tool names belonging to the subfleet server.
	subfleetToolPrefix = "mcp__subfleet__"

	// subfleetInitTool is the Pi MCP tool name for subfleet init.
	subfleetInitTool = "mcp__subfleet__init"
)

// sessionStartInput decodes Pi's session-start stdin JSON payload.
type sessionStartInput struct {
	// SessionID identifies the Pi session.
	SessionID string `json:"session_id"`
	// CWD is the session's working directory reported by Pi.
	CWD string `json:"cwd"`
	// Reason classifies the session-start trigger (startup, new, fork, resume, or reload).
	Reason string `json:"reason"`
}

// compactInput decodes Pi's compact stdin JSON payload.
type compactInput struct {
	// SessionID identifies the compacted Pi session.
	SessionID string `json:"session_id"`
	// CWD is the session's working directory reported by Pi.
	CWD string `json:"cwd"`
}

// postToolInput decodes Pi's post-tool stdin JSON payload.
type postToolInput struct {
	// SessionID identifies the Pi session executing the tool.
	SessionID string `json:"session_id"`
	// ToolName is the invoked tool name (for example, mcp__subfleet__init).
	ToolName string `json:"tool_name"`
	// ToolInput holds the raw JSON input arguments passed to the tool.
	ToolInput jsontext.Value `json:"tool_input"`
	// ToolResponse holds the raw JSON response returned by the tool.
	ToolResponse jsontext.Value `json:"tool_response"`
}

// hookReply is Pi's hook response envelope carrying injected context content.
type hookReply struct {
	// Content is the text injected into the Pi session context.
	Content string `json:"content"`
}

// handleSessionStart dispatches startup/new/fork and resume events for Pi session-start hooks.
func handleSessionStart(ctx context.Context, runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[sessionStartInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	if runner == nil {
		return nil, nil
	}

	var msg string
	switch input.Reason {
	case reasonStartup, reasonNew, reasonFork:
		msg, err = runner.SessionStart(ctx, hook.SessionStartInput{
			InheritsInstructions: false,
			IncludeInstructions:  false,
			ConversationID:       input.SessionID,
			CWD:                  input.CWD,
			BoundSession:         env.BoundSession,
			ManagedByHooks:       env.ManagedByHooks,
			CheckpointSource:     "",
		})
	case reasonResume:
		msg, err = runner.Restore(ctx, hook.RestoreInput{
			RetainsInstructions: false,
			IncludeInstructions: false,
			ConversationID:      input.SessionID,
			CWD:                 input.CWD,
			BoundSession:        env.BoundSession,
			ManagedByHooks:      env.ManagedByHooks,
			RequireCheckpoint:   false,
			CheckpointSource:    "",
		})
	case reasonReload:
		return nil, nil
	default:
		return nil, nil
	}
	if err != nil || msg == "" {
		return nil, err
	}
	return marshalHookReply(msg)
}

// handleCompact restores Subfleet context after Pi session compaction.
func handleCompact(ctx context.Context, runner hook.Runner, env hook.Env) ([]byte, error) {
	input, err := readHookJSON[compactInput](env.Stdin)
	if err != nil {
		return nil, err
	}
	if runner == nil {
		return nil, nil
	}

	msg, err := runner.Restore(ctx, hook.RestoreInput{
		RetainsInstructions: false,
		IncludeInstructions: false,
		ConversationID:      input.SessionID,
		CWD:                 input.CWD,
		BoundSession:        env.BoundSession,
		ManagedByHooks:      env.ManagedByHooks,
		RequireCheckpoint:   false,
		CheckpointSource:    "",
	})
	if err != nil || msg == "" {
		return nil, err
	}
	return marshalHookReply(msg)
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

// marshalHookReply encodes Pi's hook response envelope.
func marshalHookReply(msg string) ([]byte, error) {
	return json.Marshal(hookReply{
		Content: msg,
	})
}
