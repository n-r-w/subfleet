package webmonitor

import (
	"cmp"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// Tool summaries cap inline payload bytes independently from the single-line preview.
const (
	summaryInlinePayloadBytes = 256
	toolPreviewMaxRunes       = 200
)

// deferNestedPayload reserves child commands and results for detail reads on pages and live streams.
func deferNestedPayload(children execution.NestedTools) bool {
	return len(children) > 0
}

// genericTaskTool identifies tools whose payload is not already owned by a structured projection.
func genericTaskTool(row *web.TaskActivity) bool {
	return row.Chat.IsSome() && row.Action.IsNone() && row.ChildSettlement.IsNone() &&
		row.WorkflowCall.IsNone() && row.Subagent.IsNone() &&
		(row.Kind == execution.EventKind(execution.ToolCall) || row.Kind == execution.EventKind(execution.ToolResult))
}

// History pages bound raw selection and the discount for each folded run.
const (
	maxSummaryRawRows  = 250
	maxFoldedRunCredit = 60
)

// pageDensity estimates display rows after folding consecutive intermediate steps.
type pageDensity struct {
	run  int // Length of the current foldable run.
	cost int // Display rows charged so far.
}

// allows keeps a discounted continuation with its first step even at the display limit.
func (d pageDensity) allows(foldable bool, limit int) bool {
	return d.cost < limit || (foldable && d.run > 0 && d.run < maxFoldedRunCredit)
}

// add charges one row for a run and one per step beyond its bounded credit.
func (d *pageDensity) add(foldable bool) {
	if foldable {
		d.run++
		if d.run > 1 && d.run <= maxFoldedRunCredit {
			return
		}
	} else {
		d.run = 0
	}
	d.cost++
}

// foldableSessionStep discounts thoughts and successful foreground tools.
func foldableSessionStep(entry transcript.Entry) bool {
	return entry.Kind == transcript.Thinking ||
		(entry.Kind == transcript.Tool && entry.ToolState == transcript.ToolSucceeded && !entry.ToolBackground &&
			entry.WorkflowCall.IsNone() && entry.Subagent.IsNone())
}

// foldableTaskStep estimates the density of plain intermediate steps in the history view.
func foldableTaskStep(row *web.TaskActivity) bool {
	item := row.Chat.OrEmpty()
	if item.ToolFailed || item.ToolBackground || item.Diagnostic != "" {
		return false
	}
	return row.Kind == execution.EventKind(execution.Thinking) ||
		(genericTaskTool(row) && (row.Kind == execution.EventKind(execution.ToolResult) || row.CompletedAt.IsSome()))
}

// mergeTaskTool adapts a projected observation to the shared logical tool fold.
func mergeTaskTool(previous *transcript.ManagedTool, row *web.TaskActivity) transcript.ManagedTool {
	item := row.Chat.OrEmpty()
	// Projection chooses the display result; never copy a raw output alias back into it.
	item.ToolOutput = ""
	item.Diagnostic = cmp.Or(item.Diagnostic, previous.Item.Diagnostic)
	return previous.Merge(&transcript.ManagedTool{
		Cursor:      row.Cursor,
		CreatedAt:   row.CreatedAt,
		CompletedAt: row.CompletedAt,
		Kind:        row.Kind,
		Item:        item,
	})
}

// summarizeTaskRows measures the combined logical display payload before transforming individual observations.
func summarizeTaskRows(rows []taskWindowRow, span CursorSpan) {
	tools := make(map[int64]transcript.ManagedTool)
	for i := range rows {
		row := &rows[i]
		if row.toolFirst != 0 && genericTaskTool(&row.activity) {
			previous := tools[row.toolFirst]
			tools[row.toolFirst] = mergeTaskTool(&previous, &row.activity)
		}
	}
	// The combined payload size is shared by every observation of the keyed tool.
	oversizedGroup := make(map[int64]bool, len(tools))
	for first := range tools {
		item := tools[first].Item
		oversizedGroup[first] = toolPayloadBytes(
			item.ToolSubject,
			"",
			item.Text,
			transcript.FormatToolArguments(item.ToolArgs),
		) > summaryInlinePayloadBytes
	}
	for i := range rows {
		row := &rows[i]
		if !genericTaskTool(&row.activity) {
			continue
		}
		var split, oversized bool
		if row.toolFirst != 0 {
			split = row.toolFirst < span.First || row.toolLast > span.Last
			oversized = oversizedGroup[row.toolFirst]
		}
		summarizeTaskActivity(&row.activity, split, oversized)
	}
}

// summarizeTaskActivity keeps a collapsed label and omits oversized payload for a generic tool.
func summarizeTaskActivity(row *web.TaskActivity, split, oversized bool) {
	item := row.Chat.OrEmpty()
	args := transcript.FormatToolArguments(item.ToolArgs)
	row.ToolPreview = transcript.BuildToolPreview(item.ToolSubject, args, item.Text, toolPreviewMaxRunes)
	oversized = oversized || toolPayloadBytes(item.ToolSubject, "", item.Text, args) > summaryInlinePayloadBytes
	row.ToolPayloadDeferred = row.ToolPayloadDeferred || split || oversized
	if oversized {
		item.ToolArgs, row.ToolArgLinks = nil, nil
		item.Text, item.ToolOutput = "", ""
		if len(item.ToolSubject) > summaryInlinePayloadBytes {
			item.ToolSubject = ""
		}
		row.Chat = mo.Some(item)
	}
}

// displayTranscriptResult includes output promoted into the transcript's secondary field.
func displayTranscriptResult(entry *transcript.Entry) string {
	if entry.Result == "" && entry.SoleResult {
		return entry.Detail
	}
	return entry.Result
}

// transcriptToolPreview supplies the same compact label to session history and detail reads.
func transcriptToolPreview(entry *transcript.Entry) string {
	return transcript.BuildToolPreview(
		entry.Subject,
		entry.ToolArgs,
		cmp.Or(displayTranscriptResult(entry), entry.Detail),
		toolPreviewMaxRunes,
	)
}

// summarizeTranscriptEntry measures display output before session argument grants or wire mapping.
func summarizeTranscriptEntry(entry *transcript.Entry) (string, bool) {
	if entry.Kind != transcript.Tool || entry.WorkflowCall.IsSome() || entry.Subagent.IsSome() {
		return "", false
	}
	result := displayTranscriptResult(entry)
	preview := transcriptToolPreview(entry)
	if toolPayloadBytes(entry.Subject, entry.Detail, result, entry.ToolArgs) <= summaryInlinePayloadBytes {
		return preview, false
	}
	entry.ToolArgs = nil
	entry.Result, entry.SoleResult = "", false
	if entry.Detail == result || len(entry.Detail) > summaryInlinePayloadBytes {
		entry.Detail = ""
	}
	if len(entry.Subject) > summaryInlinePayloadBytes {
		entry.Subject = ""
	}
	return preview, true
}

// toolPayloadBytes counts display aliases once per distinct field value and counts formatted key/value bytes.
func toolPayloadBytes(subject, detail, result string, args []transcript.ToolArgument) int {
	size := len(subject) + len(result)
	if detail != result && detail != subject {
		size += len(detail)
	}
	for _, arg := range args {
		size += len(arg.Key) + len(arg.Value)
	}
	return size
}

// taskProseFold owns the accumulated text and latest projected fields for one managed prose item.
type taskProseFold struct {
	row  taskWindowRow   // Latest fields anchored at the first fact.
	text strings.Builder // Accumulates deltas without repeatedly copying a growing answer.
}

// add folds a fact at the item's existing anchor, or starts a new anchor.
func (f *taskProseFold) add(row *taskWindowRow) {
	next := *row
	item := next.activity.Chat.OrEmpty()
	if f.row.cursor() != 0 {
		next.activity.EndCursor = mo.Some(next.cursor())
		next.activity.Cursor, next.activity.CreatedAt, next.cwd = f.row.cursor(), f.row.activity.CreatedAt, f.row.cwd
	}
	if !item.Delta {
		f.text.Reset()
	}
	f.text.WriteString(item.Text)
	item.Text, item.Delta = f.text.String(), false
	next.activity.Chat = mo.Some(item)
	f.row = next
}

// foldTaskProse coalesces managed prose at its canonical source position, resolving exact interior anchors.
func foldTaskProse(rows []taskWindowRow, around mo.Option[int64]) ([]taskWindowRow, mo.Option[int64]) {
	folded := make(map[taskItemKey]*taskProseFold)
	var requested mo.Option[taskItemKey]
	output := make([]taskWindowRow, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		key := taskKey(&row.activity)
		if key.attempt == 0 || key.tool || !taskProse(&row.activity) {
			output = append(output, *row)
			continue
		}
		if around.OrEmpty() == row.cursor() {
			requested = mo.Some(key)
		}
		entry := folded[key]
		if entry == nil {
			entry = &taskProseFold{}
			folded[key] = entry
		}
		entry.add(row)
		if entry.row.activity.Kind == execution.EventKind(execution.Thinking) && !visibleTaskRow(&entry.row.activity) {
			// A blank authoritative snapshot ends the previous anchor; later deltas start a new one.
			delete(folded, key)
		}
	}
	var resolved mo.Option[int64]
	for key, entry := range folded {
		if target, ok := requested.Get(); ok && key == target && entry.row.cursor() < around.OrEmpty() {
			resolved = mo.Some(entry.row.cursor())
		}
		output = append(output, entry.row)
	}
	slices.SortFunc(output, func(a, b taskWindowRow) int { return cmp.Compare(a.cursor(), b.cursor()) })
	return output, resolved
}

// taskProse includes a terminal managed answer snapshot but not an unrelated empty settlement.
func taskProse(row *web.TaskActivity) bool {
	return row.Kind == execution.EventKind(execution.Text) || row.Kind == execution.EventKind(execution.Thinking) ||
		(row.Kind == execution.TurnFinished && row.Chat.OrEmpty().Text != "")
}
