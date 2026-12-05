package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	itemStarted    = "item/started"   // itemStarted reports native tool execution beginning.
	itemCompleted  = "item/completed" // itemCompleted reports completed assistant and tool output.
	turnCompleted  = "turn/completed" // turnCompleted carries the authoritative native terminal result.
	turnDiagnostic = "error"          // turnDiagnostic reports a turn fault that may be retried.
	completed      = "completed"      // completed identifies native completion.
	interrupted    = "interrupted"    // interrupted identifies native cancellation.
	failed         = "failed"         // failed identifies native failure.
	declined       = "declined"       // declined identifies a rejected tool operation.
	agentMessage   = "agentMessage"   // agentMessage identifies assistant text items.
)

// observedTurn tracks observations across local prompts that share one native turn.
type observedTurn struct {
	id           string
	text         answerText
	segment      int64
	partitioned  bool
	terminalOnly bool // terminalOnly retains the control target without assigning further progress.
	items        map[string]itemObservation
}

// itemObservation remembers the prompt owning an item and suppresses duplicate completions.
type itemObservation struct {
	segment   int64
	completed bool
}

// notification includes the fields used for turn attribution and normalization.
type notification struct {
	ThreadID  string         `json:"threadId"`
	TurnID    string         `json:"turnId"`
	Item      jsontext.Value `json:"item"`
	Turn      nativeTurn     `json:"turn"`
	Error     turnError      `json:"error"`
	WillRetry bool           `json:"willRetry"`
}

// nativeTurn describes the relevant fields of a terminal turn snapshot.
type nativeTurn struct {
	ID        string           `json:"id"`
	Status    string           `json:"status"`
	Error     turnError        `json:"error"`
	Items     []jsontext.Value `json:"items"`
	ItemsView string           `json:"itemsView"`
}

// turnError preserves Codex's original terminal or diagnostic text.
type turnError struct {
	Message string         `json:"message"`
	Details string         `json:"additionalDetails"`
	Info    jsontext.Value `json:"codexErrorInfo"`
}

// message returns the original nonempty text fields and the optional native error variant.
func (e turnError) message() string {
	var parts []string
	for _, part := range []string{e.Message, e.Details} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(e.Info) != 0 && e.Info.Kind() != jsontext.KindNull {
		const label = "codexErrorInfo: "
		parts = append(parts, label+string(e.Info))
	}
	return strings.Join(parts, "\n")
}

// observer routes notifications with the lifetime of the operation consuming them.
func (s *protocol) observer(ctx context.Context) func(envelope) error {
	return func(frame envelope) error { return s.observe(ctx, frame) }
}

// observe ignores unverifiable notifications and emits output only for the current thread and turn.
func (s *protocol) observe(ctx context.Context, frame envelope) error {
	if s.active.id == "" {
		return nil
	}
	n, ok := decodeNotification(frame.Params)
	if !ok || n.ThreadID != s.thread {
		return nil
	}
	if frame.Method == turnCompleted && n.Turn.ID == s.active.id {
		return s.settle(ctx, n.Turn)
	}
	if s.active.terminalOnly || n.TurnID != s.active.id {
		return nil
	}
	progress, prior := s.active.progress(n, frame.Method)
	if progress.Kind == "" {
		return nil
	}
	event := session.NewOutputEvent(s.handle.request.Epoch, progress)
	event.PriorTurns = prior
	return s.emit(ctx, event)
}

// decodeNotification accepts a native payload without treating unrelated protocol traffic as a turn fault.
func decodeNotification(raw jsontext.Value) (notification, bool) {
	var n notification
	decoded := json.Unmarshal(raw, &n) == nil
	return n, decoded
}

// progress associates an item with the prompt that first observed it.
func (t *observedTurn) progress(n notification, method string) (progress state.Progress, priorTurns int64) {
	switch method {
	case turnDiagnostic:
		return n.diagnostic(), 0
	case itemStarted, itemCompleted:
		var item nativeItem
		if json.Unmarshal(n.Item, &item) == nil {
			return t.recordItem(item, method == itemStarted)
		}
	}
	return state.Progress{}, 0
}

// diagnostic retains transient native errors without settling a turn.
func (n notification) diagnostic() state.Progress {
	message := n.Error.message()
	if message == "" {
		return state.Progress{}
	}
	if n.WillRetry {
		const retrying = "Retrying: "
		message = retrying + message
	}
	return state.Progress{
		Kind:    state.Diagnostic,
		Text:    message,
		Tool:    "",
		ToolID:  "",
		Subject: "",
		Args:    nil,
		Failed:  false,
	}
}

// recordItem keeps a late completion on the prompt that observed its start and ignores repeats.
func (t *observedTurn) recordItem(item nativeItem, start bool) (progress state.Progress, priorTurns int64) {
	if t.partitioned && item.ID == "" {
		return state.Progress{}, 0
	}
	existing, seen := t.items[item.ID]
	if seen && (start || existing.completed) {
		return state.Progress{}, 0
	}
	// A steered answer needs the item's start on the same side of the delivery boundary.
	if !seen && !start && t.segment > 0 && item.Type == agentMessage {
		return state.Progress{}, 0
	}
	owner := t.segment
	if seen {
		owner = existing.segment
	}
	if item.ID != "" {
		if t.items == nil {
			t.items = make(map[string]itemObservation)
		}
		t.items[item.ID] = itemObservation{
			segment:   owner,
			completed: !start,
		}
	}
	if !start && owner == t.segment {
		t.text.record(item)
	}
	return item.progress(start), t.segment - owner
}

// settle publishes exactly one terminal result for the currently attributed native turn.
func (s *protocol) settle(ctx context.Context, turn nativeTurn) error {
	var result session.Settlement
	var note error
	switch turn.Status {
	case completed:
		result.Response = s.active.answer(turn)
	case interrupted:
		result.Stopped = true
		if detail := turn.Error.message(); detail != "" {
			note = errors.New(detail)
		}
	case failed:
		message := turn.Error.message()
		if message == "" {
			message = "Codex turn failed without an error message"
		}
		result.Failure = errors.New(message)
	default:
		return nil
	}
	s.active = observedTurn{}
	event := session.NewSettlementEvent(s.handle.request.Epoch, result)
	event.Cause = note
	return s.emit(ctx, event)
}

// fileChange identifies an affected path for progress display.
type fileChange struct {
	Path string         `json:"path"`
	Kind jsontext.Value `json:"kind"`
}

// nativeItem contains the observable portion of a Codex thread item.
type nativeItem struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	Text      string         `json:"text"`
	Phase     string         `json:"phase"`
	Summary   []string       `json:"summary"`
	Content   []string       `json:"content"`
	Command   string         `json:"command"`
	CWD       *string        `json:"cwd"`
	Output    string         `json:"aggregatedOutput"`
	Status    string         `json:"status"`
	ExitCode  int            `json:"exitCode"`
	Changes   []fileChange   `json:"changes"`
	Server    string         `json:"server"`
	Tool      string         `json:"tool"`
	Arguments jsontext.Value `json:"arguments"`
	Query     string         `json:"query"`
	Error     turnError      `json:"error"`
}

// progress translates native items without assigning a turn outcome to tool or assistant progress.
func (i nativeItem) progress(start bool) state.Progress {
	const reasoning = "reasoning"
	switch i.Type {
	case agentMessage:
		if !start && i.Text != "" {
			return state.Progress{
				Kind:    state.Text,
				Text:    i.Text,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			}
		}
	case reasoning:
		if text := strings.Join(append(slices.Clone(i.Summary), i.Content...), "\n"); !start && text != "" {
			return state.Progress{
				Kind:    state.Thinking,
				Text:    text,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			}
		}
	default:
		return i.toolProgress(start)
	}
	return state.Progress{}
}

// toolProgress reports effects within a run without making a tool failure a terminal turn result.
func (i nativeItem) toolProgress(start bool) state.Progress {
	const (
		commandTool = "commandExecution"
		fileTool    = "fileChange"
		mcpTool     = "mcpToolCall"
		searchTool  = "webSearch"
	)
	var p state.Progress
	switch i.Type {
	case commandTool:
		p.Tool, p.Text = i.Type, i.Command
		if start {
			p.Subject, p.Args = i.Command, i.commandArguments()
		} else {
			p.Text = i.commandResult()
		}
	case fileTool:
		paths := make([]string, 0, len(i.Changes))
		for _, change := range i.Changes {
			paths = append(paths, change.Path)
		}
		p.Tool, p.Text = i.Type, strings.Join(paths, ", ")
		if start {
			p.Subject, p.Args = p.Text, map[string]any{"changes": i.changeArguments()}
		}
	case mcpTool:
		p.Tool, p.Text = i.Tool, i.Error.message()
		if i.Server != "" {
			p.Tool = i.Server + "/" + i.Tool
		}
		if start {
			p.Args = common.ToolArguments(i.Arguments)
			p.Subject = common.DefaultToolSubject(p.Args)
		}
	case searchTool:
		p.Tool, p.Text = i.Type, i.Query
		// A standalone search can first supply its query on completion.
		if i.Query != "" {
			p.Subject, p.Args = i.Query, map[string]any{"query": i.Query}
		}
	default:
		return p
	}
	p.ToolID, p.Kind = i.ID, state.ToolCall
	if !start {
		p.Kind = state.ToolResult
		p.Failed = i.Status == failed || i.Status == declined || i.ExitCode != 0 || i.Error.message() != ""
	}
	return p
}

// commandArguments preserves the command and its working directory when reported.
func (i nativeItem) commandArguments() map[string]any {
	args := map[string]any{"command": i.Command}
	if i.CWD != nil {
		args["cwd"] = *i.CWD
	}
	return args
}

// changeArguments describes the affected paths and operations without copying diff output.
func (i nativeItem) changeArguments() []map[string]any {
	changes := make([]map[string]any, 0, len(i.Changes))
	for _, change := range i.Changes {
		args := map[string]any{"path": change.Path}
		if len(change.Kind) != 0 {
			var kind any
			if err := json.Unmarshal(change.Kind, &kind); err == nil {
				args["kind"] = kind
			}
		}
		changes = append(changes, args)
	}
	return changes
}

// commandResult keeps command output alongside a nonzero exit status.
func (i nativeItem) commandResult() string {
	if i.ExitCode == 0 {
		return i.Output
	}
	const commandExit = "Command exited with code %d"
	detail := fmt.Sprintf(commandExit, i.ExitCode)
	if i.Output != "" {
		detail += "\n" + i.Output
	}
	return detail
}
