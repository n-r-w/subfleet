package execution

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// AttachHint names a verified local tmux endpoint and pane while its handle is attached.
type AttachHint struct {
	SocketPath string
	PaneID     string
}

// HistoryEvent is one durable sequence entry with the facts recorded for that event.
type HistoryEvent struct {
	SessionID    string
	Seq          int64
	PromptNumber int64
	Kind         EventKind
	CreatedAt    time.Time
	Facts        HistoryFacts
}

// HistoryFacts holds the recorded values of one history entry, including explicitly recorded zero values.
type HistoryFacts struct {
	StoppedBy        mo.Option[string]
	BackendID        mo.Option[string]
	Prompt           mo.Option[string]
	OutputKind       mo.Option[OutputKind]
	Text             mo.Option[string]
	ToolName         mo.Option[string]
	ToolCallID       mo.Option[string]
	ToolSubject      mo.Option[string]
	ToolArgs         map[string]any // ToolArgs is nil when no argument object was recorded.
	Failed           mo.Option[bool]
	Outcome          mo.Option[Outcome]
	Response         mo.Option[string]
	Failure          mo.Option[HistoryFailure]
	Detail           mo.Option[string]
	PaneScreen       mo.Option[string]
	HandlerID        mo.Option[string]
	InstalledVersion mo.Option[string]
	Workflow         mo.Option[workflow.Event]
}

// HistoryFailure is the original failure and the classification recorded with it.
type HistoryFailure struct {
	Code           string
	Message        string
	Uncertain      bool
	MayHaveEffects mo.Option[bool]
}
