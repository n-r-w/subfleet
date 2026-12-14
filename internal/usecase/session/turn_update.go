package session

import (
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TurnUpdate commits one ordered event, the resulting view, and any terminal result together.
type TurnUpdate struct {
	FailedAssignment  mo.Option[string]
	View              state.View
	Event             state.EventKind
	BackendID         string
	Prompt            string
	WithContext       bool // WithContext marks accepted input that carried workflow guidance.
	Progress          state.Progress
	Detail            string
	SubmissionFailure mo.Option[state.FailureError]
	Binding           PreparedLaunch
	DriverState       DriverState
	PaneScreen        string
	PromptNumber      int64
	EventPromptNumber int64
	At                time.Time
	StartedAt         time.Time
}

// protectObservation strips credentials before any output reaches durable history.
func (u *TurnUpdate) protectObservation() {
	p := &u.Progress
	if p.Kind != state.ToolCall && p.Kind != state.ToolResult {
		return
	}
	p.Text = state.MaskBearers(p.Text)
	p.Tool = state.MaskBearers(p.Tool)
	p.ToolID = state.MaskBearers(p.ToolID)
	p.Subject = state.MaskBearers(p.Subject)
	if p.Args != nil {
		p.Args = cleanArguments(p.Args)
	}
}

// cleanArguments removes reserved fields without mutating native delivery state.
func cleanArguments(args map[string]any) map[string]any {
	const ownerKey = "orchestrator_token"
	clean := make(map[string]any, len(args))
	for key, value := range args {
		if key != ownerKey {
			clean[state.MaskBearers(key)] = cleanValue(value)
		}
	}
	return clean
}

// cleanValue handles nested JSON objects and arrays in observed arguments.
func cleanValue(value any) any {
	switch v := value.(type) {
	case string:
		return state.MaskBearers(v)
	case map[string]any:
		return cleanArguments(v)
	case []any:
		clean := make([]any, len(v))
		for i, x := range v {
			clean[i] = cleanValue(x)
		}
		return clean
	default:
		return v
	}
}
