// Package settlement owns Codex turn observation, progress decoding, and turn settlement.
package settlement

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

const (
	completed        = framing.TurnStatusCompleted   // completed identifies native completion.
	interrupted      = framing.TurnStatusInterrupted // interrupted identifies native cancellation.
	failed           = framing.TurnStatusFailed      // failed identifies native failure.
	declined         = "declined"                    // declined identifies a rejected tool operation.
	agentMessage     = "agentMessage"                // agentMessage identifies assistant text items.
	reasoningItem    = "reasoning"                   // reasoningItem identifies assistant thinking items.
	finalAnswer      = "final_answer"                // finalAnswer identifies the explicit terminal assistant answer.
	asyncDelivery    = "async"                       // asyncDelivery identifies async user-messaging assistant items.
	answerPartJoiner = "\n\n"                        // answerPartJoiner separates preserved async items from the answer.
	itemsUnloaded    = "notLoaded"                   // itemsUnloaded identifies a terminal without loaded items.
)

// ObservedTurn tracks observations across local prompts that share one native turn.
type ObservedTurn struct {
	// id is the active native turn identifier, or empty when idle.
	id string
	// attempt binds observations to the acknowledged ordinary attempt in managed mode.
	attempt int64
	// text accumulates eligible assistant answer messages for the current segment.
	text answerText
	// segment counts prompt boundaries established by accepted steers within this turn.
	segment int64
	// partitioned marks that a steer crossed this turn, disabling terminal snapshot fallback.
	partitioned bool
	// terminalOnly suppresses progress output while draining for turn/completed.
	terminalOnly bool
	// items maps item IDs to the owning segment and whether completion was observed.
	items map[string]itemObservation
	// reasoning tracks the latest streaming reasoning section per live item to insert section breaks.
	reasoning map[string]reasoningCursor
}

// reasoningCursor records the latest reasoning stream section emitted for one live item.
type reasoningCursor struct {
	// method distinguishes summaryTextDelta from textDelta.
	method string
	// index is summaryIndex or contentIndex within that stream.
	index int64
}

// itemObservation remembers the prompt owning an item and suppresses duplicate completions.
type itemObservation struct {
	// segment is the prompt segment that first observed this item.
	segment int64
	// completed records whether item/completed has already been emitted for this item.
	completed bool
	// final identifies an explicit regular answer, excluding async messages.
	final bool
}

// asyncMessage records one async agentMessage item for deduplicated chronological settlement.
type asyncMessage struct {
	// id is the native item identifier when supplied.
	id string
	// text is the async assistant message body.
	text string
}

// answerText retains eligible messages without letting fallback text replace an explicit answer.
type answerText struct {
	// async holds preserved async final-answer messages in chronological order.
	async []asyncMessage
	// final holds the latest explicit final_answer message text.
	final string
	// unphased holds the latest unphased assistant message text used as a fallback.
	unphased string
	// finalID and unphasedID record the native item IDs for final and unphased text.
	finalID, unphasedID string
}

// StartTurn initializes observation state for a newly accepted native turn.
func (t *ObservedTurn) StartTurn(id string) {
	*t = ObservedTurn{
		id:           id,
		attempt:      0,
		text:         answerText{},
		segment:      0,
		partitioned:  false,
		terminalOnly: false,
		items:        nil,
		reasoning:    nil,
	}
}

// ActiveTurnID returns the currently observed native turn identifier, if any.
func (t *ObservedTurn) ActiveTurnID() string {
	return t.id
}

// MarkPartitioned marks the active turn as spanning a steer boundary so terminal snapshots cannot be attributed.
func (t *ObservedTurn) MarkPartitioned() {
	t.partitioned = true
}

// MarkTerminalOnly retains the control target without assigning further progress.
func (t *ObservedTurn) MarkTerminalOnly() {
	t.terminalOnly = true
}

// AdvanceSegment moves attribution to the next steered prompt segment.
func (t *ObservedTurn) AdvanceSegment() {
	t.segment++
	t.text = answerText{}
}

// ClearTurn resets all active turn observation state.
func (t *ObservedTurn) ClearTurn() {
	*t = ObservedTurn{}
}

// Observe ignores unverifiable notifications and emits output or settlement only for the current thread and turn.
func (t *ObservedTurn) Observe(
	ctx context.Context,
	thread string,
	epoch uint64,
	frame framing.Envelope,
	emit func(context.Context, executionuc.DriverEvent) error,
) error {
	if t.id == "" {
		return nil
	}
	n, ok := framing.DecodeNotification(frame.Params)
	if !ok || n.ThreadID != thread {
		return nil
	}
	if frame.Method == framing.TurnCompleted && n.Turn.ID == t.id {
		return t.settle(ctx, epoch, n.Turn, emit)
	}
	if t.terminalOnly || n.TurnID != t.id {
		return nil
	}
	if t.attempt != 0 {
		return t.managedProgress(ctx, epoch, frame, n, emit)
	}
	progress, prior := t.progress(n, frame.Method)
	if progress.Kind == "" {
		return nil
	}
	event := executionuc.NewOutputEvent(epoch, progress)
	event.PriorTurns = prior
	return emit(ctx, event)
}

// progress associates an item with the prompt that first observed it.
func (t *ObservedTurn) progress(n framing.Notification, method string) (progress execution.Progress, priorTurns int64) {
	switch method {
	case framing.TurnDiagnostic:
		return diagnostic(n), 0
	case framing.ItemStarted, framing.ItemCompleted:
		var item nativeItem
		if json.Unmarshal(n.Item, &item) == nil {
			return t.recordItem(item, method == framing.ItemStarted)
		}
	}
	return execution.Progress{}, 0
}

// diagnostic retains transient native errors without settling a turn.
func diagnostic(n framing.Notification) execution.Progress {
	message := n.Error.Text()
	if message == "" {
		return execution.Progress{}
	}
	if n.WillRetry {
		const retrying = "Retrying: "
		message = retrying + message
	}
	return execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.Diagnostic,
		Text:        message,
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	}
}

// recordItem keeps a late completion on the prompt that observed its start and ignores repeats.
func (t *ObservedTurn) recordItem(item nativeItem, start bool) (progress execution.Progress, priorTurns int64) {
	if t.partitioned && item.ID == "" {
		return execution.Progress{}, 0
	}
	existing, seen := t.items[item.ID]
	if seen && (start || existing.completed) {
		return execution.Progress{}, 0
	}
	// A steered answer needs the item's start on the same side of the delivery boundary.
	if !seen && !start && t.segment > 0 && item.Type == agentMessage {
		return execution.Progress{}, 0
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
			final:     item.isFinalAnswer(),
		}
	}
	if !start && owner == t.segment {
		t.text.record(item)
	}
	return item.observedProgress(start, t.attempt != 0), t.segment - owner
}

// settle publishes exactly one terminal result for the currently attributed native turn.
func (t *ObservedTurn) settle(
	ctx context.Context,
	epoch uint64,
	turn framing.NativeTurn,
	emit func(context.Context, executionuc.DriverEvent) error,
) error {
	var itemID string
	var result execution.Settlement
	var note error
	switch turn.Status {
	case completed:
		if t.attempt != 0 {
			itemID, result.Response = t.answers(turn).managedAnswer()
		} else {
			result.Response = t.answer(turn)
		}
	case interrupted:
		result.Stopped = true
		if detail := turn.Error.Text(); detail != "" {
			note = errors.New(detail)
		}
	case failed:
		message := turn.Error.Text()
		if message == "" {
			message = "Codex turn failed without an error message"
		}
		result.Failure = errors.New(message)
	default:
		return nil
	}
	event := executionuc.NewSettlementEvent(epoch, result).ForAttempt(t.attempt)
	event.ItemID = itemID
	if t.attempt != 0 && (result.Stopped || result.Failure != nil) {
		event.InterruptedAnswerID = t.interruptedAnswer(turn)
	}
	*t = ObservedTurn{}
	event.Cause = note
	return emit(ctx, event)
}

// interruptedAnswer refuses ambiguous starts and contrary evidence in the terminal snapshot.
func (t ObservedTurn) interruptedAnswer(turn framing.NativeTurn) mo.Option[string] {
	var target string
	for id, item := range t.items {
		if item.completed || !item.final || item.segment != t.segment {
			continue
		}
		if target != "" {
			return mo.None[string]()
		}
		target = id
	}
	if target != "" && turn.ItemsView != itemsUnloaded {
		for _, raw := range turn.Items {
			var item nativeItem
			if json.Unmarshal(raw, &item) == nil && item.ID == target &&
				(item.Status == completed || item.Delivery == asyncDelivery || (item.Phase != "" && item.Phase != finalAnswer)) {
				return mo.None[string]()
			}
		}
	}
	return mo.EmptyableToOption(target)
}

// clone returns an independent copy of answerText so snapshot replay does not alias live slices.
func (a answerText) clone() answerText {
	return answerText{
		async:      slices.Clone(a.async),
		final:      a.final,
		finalID:    a.finalID,
		unphasedID: a.unphasedID,
		unphased:   a.unphased,
	}
}

// record retains eligible assistant messages, tracking async deliveries separately from regular answers.
func (a *answerText) record(item nativeItem) {
	if item.Type != agentMessage || strings.TrimSpace(item.Text) == "" {
		return
	}
	if item.Delivery == asyncDelivery {
		if item.Phase == finalAnswer || item.Phase == "" {
			if !a.hasAsync(item.ID, item.Text) {
				a.async = append(a.async, asyncMessage{
					id:   item.ID,
					text: item.Text,
				})
			}
		}
		return
	}
	switch item.Phase {
	case finalAnswer:
		a.final, a.finalID = item.Text, item.ID
	case "":
		a.unphased, a.unphasedID = item.Text, item.ID
	}
}

// hasAsync reports whether an async item with the same identity (or text when ID is absent) was already recorded.
func (a answerText) hasAsync(id, text string) bool {
	for _, existing := range a.async {
		if id != "" && existing.id != "" {
			if existing.id == id {
				return true
			}
			continue
		}
		if existing.text == text {
			return true
		}
	}
	return false
}

// response joins any preserved async messages before the regular final answer (or unphased fallback).
func (a answerText) response() string {
	regular := a.final
	if regular == "" {
		regular = a.unphased
	}
	if len(a.async) == 0 {
		return regular
	}
	parts := make([]string, 0, len(a.async)+1)
	for _, msg := range a.async {
		parts = append(parts, msg.text)
	}
	if regular != "" {
		parts = append(parts, regular)
	}
	return strings.Join(parts, answerPartJoiner)
}

// answer chooses from live items and, for an unpartitioned turn, a loaded terminal snapshot.
func (t ObservedTurn) answer(terminal framing.NativeTurn) string {
	return t.answers(terminal).response()
}

// answers merges live answer text with loaded terminal snapshot items on unpartitioned turns.
func (t ObservedTurn) answers(terminal framing.NativeTurn) answerText {
	answer := t.text.clone()
	if !t.partitioned && terminal.ItemsView != itemsUnloaded {
		for _, raw := range terminal.Items {
			var item nativeItem
			if json.Unmarshal(raw, &item) == nil {
				answer.record(item)
			}
		}
	}
	return answer
}

// fileChange pairs the operation on a path with any supplied diff.
type fileChange struct {
	// Path is the workspace file path affected by the change.
	Path string `json:"path"`
	// Kind holds the raw JSON change operation descriptor.
	Kind jsontext.Value `json:"kind"`
	// Diff holds the unified diff text when supplied by Codex.
	Diff mo.Option[string] `json:"diff"`
}

// nativeItem contains the observable portion of a Codex thread item.
type nativeItem struct {
	// Type discriminates the native Codex item variant.
	Type string `json:"type"`
	// ID is the native item identifier used for deduplication and correlation.
	ID string `json:"id"`
	// Text is the assistant message body for agentMessage items.
	Text string `json:"text"`
	// Phase identifies commentary, partial_answer, or final_answer agentMessage items.
	Phase string `json:"phase"`
	// Delivery marks async assistant messages preserved alongside the regular final answer.
	Delivery string `json:"delivery"`
	// Summary holds reasoning summary lines.
	Summary []string `json:"summary"`
	// Content holds reasoning detail lines.
	Content []string `json:"content"`
	// Command is the shell command string for commandExecution items.
	Command string `json:"command"`
	// CWD is the optional working directory reported for commandExecution items.
	CWD *string `json:"cwd"`
	// Output holds combined stdout and stderr for commandExecution items.
	Output string `json:"aggregatedOutput"`
	// Status reports completion state such as completed, failed, or declined.
	Status string `json:"status"`
	// ExitCode is the process exit status for commandExecution items.
	ExitCode int `json:"exitCode"`
	// Changes lists file modifications for fileChange items.
	Changes []fileChange `json:"changes"`
	// Server names the MCP server for mcpToolCall items.
	Server string `json:"server"`
	// Tool names the invoked MCP tool for mcpToolCall items.
	Tool string `json:"tool"`
	// Arguments holds the raw JSON arguments for mcpToolCall items.
	Arguments jsontext.Value `json:"arguments"`
	// Result holds the raw JSON output payload for mcpToolCall items.
	Result jsontext.Value `json:"result"`
	// Query is the display query text for webSearch items.
	Query string `json:"query"`
	// Action holds the raw JSON search action for webSearch items.
	Action jsontext.Value `json:"action"`
	// Results holds the raw JSON result array for webSearch items.
	Results jsontext.Value `json:"results"`
	// Error carries item-level error details when reported.
	Error framing.TurnError `json:"error"`
}

// isFinalAnswer excludes fallback text and out-of-band messages.
func (i nativeItem) isFinalAnswer() bool {
	return i.Type == agentMessage && i.Phase == finalAnswer && i.Delivery != asyncDelivery
}

// isAssistantProse identifies the native items that may stream managed prose deltas.
func (i nativeItem) isAssistantProse() bool {
	return i.Type == agentMessage || i.Type == reasoningItem
}

// observedProgress exposes a managed start snapshot without completing its item.
func (i nativeItem) observedProgress(start, managed bool) execution.Progress {
	if managed && i.Type == agentMessage {
		return i.progress(false)
	}
	return i.progress(start)
}

// progress translates native items without assigning a turn outcome to tool or assistant progress.
func (i nativeItem) progress(start bool) execution.Progress {
	switch i.Type {
	case agentMessage:
		if !start && i.Text != "" {
			return execution.Progress{
				NestedTools: nil,
				Background:  false,
				ToolServer:  "",
				ToolOutput:  "",
				Kind:        execution.Text,
				Text:        i.Text,
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      false,
			}
		}
	case reasoningItem:
		if text := strings.Join(append(slices.Clone(i.Summary), i.Content...), "\n"); !start && text != "" {
			return execution.Progress{
				NestedTools: nil,
				Background:  false,
				ToolServer:  "",
				ToolOutput:  "",
				Kind:        execution.Thinking,
				Text:        text,
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      false,
			}
		}
	default:
		return i.toolProgress(start)
	}
	return execution.Progress{}
}

// toolProgress reports effects within a run without making a tool failure a terminal turn result.
func (i nativeItem) toolProgress(start bool) execution.Progress {
	const (
		commandTool = "commandExecution"
		fileTool    = "fileChange"
		mcpTool     = "mcpToolCall"
		searchTool  = "webSearch"
	)
	var p execution.Progress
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
			const (
				pathsKey   = "paths"
				changesKey = "changes"
			)
			p.Subject, p.Args = p.Text, map[string]any{pathsKey: paths, changesKey: i.changeArguments()}
		} else {
			p.Text = i.changeResult(p.Text)
		}
	case mcpTool:
		p = i.mcpProgress(start)
	case searchTool:
		p.Tool, p.Text = i.Type, i.Query
		p.Subject, p.Args = i.Query, i.searchArguments()
		if !start {
			p.Text = i.searchResult()
		}
	default:
		return p
	}
	p.ToolID, p.Kind = i.ID, execution.ToolCall
	if !start {
		p.Kind = execution.ToolResult
		p.Failed = p.Failed || i.Status == failed || i.Status == declined || i.ExitCode != 0 || i.Error.Text() != ""
	}
	return p
}

// searchArguments keeps the actual action even when the display query is abbreviated or missing.
func (i nativeItem) searchArguments() map[string]any {
	const (
		queryKey  = "query"
		actionKey = "action"
	)
	action := common.ToolArguments(i.Action)
	if i.Query == "" && action == nil {
		return nil
	}
	args := make(map[string]any)
	if i.Query != "" {
		args[queryKey] = i.Query
	}
	if action != nil {
		args[actionKey] = action
	}
	return args
}

// searchResult retains the opaque result array or the query when no body was reported.
func (i nativeItem) searchResult() string {
	if len(i.Results) == 0 || i.Results.Kind() == jsontext.KindNull {
		return i.Query
	}
	return string(i.Results)
}

// mcpProgress retains canonical identity and keeps display payload separate from raw evidence.
func (i nativeItem) mcpProgress(start bool) execution.Progress {
	var p execution.Progress
	p.ToolServer, p.Tool = i.Server, i.Tool
	if start {
		p.Text = i.Error.Text()
		p.Args = common.ToolArguments(i.Arguments)
		p.Subject = common.DefaultToolSubject(p.Args)
		return p
	}
	p.Text = i.mcpResult()
	output, mcpFailed := normalizeMCPResult(i.Result)
	p.Failed = mcpFailed
	if native := i.Error.Text(); native != "" && output != "" {
		output = mergeMCPFailure(native, output)
	}
	if output != p.Text {
		p.ToolOutput = output
	}
	return p
}

// mcpResult keeps the entire result object alongside any independent item error.
func (i nativeItem) mcpResult() string {
	detail := i.Error.Text()
	if len(i.Result) == 0 || i.Result.Kind() == jsontext.KindNull {
		return detail
	}
	if detail != "" {
		detail += "\n"
	}
	return detail + string(i.Result)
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
			if err := json.Unmarshal(change.Kind, &kind, jsonopts.PreserveNumbers()); err == nil {
				args["kind"] = kind
			}
		}
		changes = append(changes, args)
	}
	return changes
}

// changeResult associates each supplied diff with its path, including empty file contents.
func (i nativeItem) changeResult(paths string) string {
	type fileDiff struct {
		Path string `json:"path"`
		Diff string `json:"diff"`
	}
	var diffs []fileDiff
	for _, change := range i.Changes {
		if diff, ok := change.Diff.Get(); ok {
			diffs = append(diffs, fileDiff{
				Path: change.Path,
				Diff: diff,
			})
		}
	}
	if len(diffs) == 0 {
		return paths
	}
	data, err := json.Marshal(diffs)
	if err != nil {
		return err.Error()
	}
	return string(data)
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
