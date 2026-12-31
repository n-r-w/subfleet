package memory

import (
	"cmp"
	"context"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/texthygiene"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
)

// Snapshot budgets reserve space for each category even after a large paste.
const (
	suggestionProseBytes    = 3072
	suggestionMarkersBytes  = 512
	suggestionWorkflowBytes = 160
	suggestionOutcomeBytes  = 1024
	suggestionTitleBytes    = 512
	suggestionImage         = "[image attached]"
	suggestionWorkflow      = "workflow: "
	suggestionChild         = "subagent: "
	suggestionLabel         = ": "
)

// SuggestionHistory reads one managed chat directly, independently of search indexing.
func (s *Service) SuggestionHistory(ctx context.Context, chatID string, after int64) (suggestions.History, error) {
	source, err := s.history.ReadSuggestionConversation(ctx, chatID, after)
	if err != nil {
		return suggestions.History{}, err
	}
	out := suggestions.History{
		Title:         suggestionClip(suggestionText(source.Title), suggestionTitleBytes),
		ProjectKey:    source.ProjectKey,
		Cursor:        after,
		LatestTurnID:  source.LatestTurnID,
		LatestOutcome: source.LatestOutcome,
		Turns:         nil,
	}
	// Returned queue claims are not settled turns.
	switch source.LatestOutcome.OrEmpty() {
	case execution.Completed, execution.Failed, execution.Stopped:
	default:
		out.LatestOutcome = mo.None[execution.Outcome]()
	}
	// Only a settlement advances the prefix; later independent activity belongs to the next turn.
	workflows, children := source.Workflows, source.Children
	items := make(map[int64][]ManagedItem)
	for i := range source.Items {
		item := &source.Items[i]
		id := item.Item.AttemptID
		items[id] = append(items[id], *item)
		if item.Kind != execution.TurnFinished {
			continue
		}
		var attempt ManagedAttempt
		attempt.ID, attempt.Outcome, attempt.Items = id, item.Outcome, items[id]
		delete(items, id)
		for len(workflows) != 0 && workflows[0].Cursor <= item.Cursor {
			attempt.Items = append(attempt.Items, workflows[0])
			workflows = workflows[1:]
		}
		n := 0
		for n < len(children) && children[n].Cursor <= item.Cursor {
			n++
		}
		out.Turns = append(out.Turns, suggestionTurn(&attempt, children[:n]))
		out.Cursor = item.Cursor
		children = children[n:]
	}
	return out, nil
}

// suggestionTurn shares managed row folding and category extraction but omits tool payloads entirely.
func suggestionTurn(attempt *ManagedAttempt, children []ManagedChildSettlement) string {
	var prose, transitions, settlements strings.Builder
	remaining := map[memory.BlockKind]int{
		memory.BlockUser:      suggestionProseBytes,
		memory.BlockAssistant: suggestionProseBytes,
	}
	var diagnostic string
	rows := foldManaged(attempt.Items)
	for i := range rows {
		row := &rows[i]
		item := &row.item
		if event, ok := item.Workflow.Get(); ok {
			marker := strings.Join(strings.Fields(workflowText(event)), " ")
			transitions.WriteString(
				suggestionWorkflow + suggestionClip(suggestionText(marker), suggestionWorkflowBytes) + "\n",
			)
			continue
		}
		if nativeTool(item.Kind) || item.Kind == execution.EventKind(execution.Thinking) {
			continue
		}
		if item.Kind == execution.TurnFinished {
			diagnostic = item.Item.Diagnostic
		}
		for _, block := range managedRowBlocks(row, true) {
			if block.kind == memory.BlockOutcome {
				if block.text != string(attempt.Outcome.OrEmpty()) {
					diagnostic = cmp.Or(diagnostic, block.text)
				}
				continue
			}
			budget := remaining[block.kind]
			if budget <= len(block.kind)+len(suggestionLabel)+1 {
				continue
			}
			text := suggestionText(block.text)
			if item.HasImages {
				text = joinText(suggestionImage, text)
			}
			line := suggestionClip(string(block.kind)+suggestionLabel+text, budget-1) + "\n"
			prose.WriteString(line)
			remaining[block.kind] -= len(line)
		}
	}
	for i := range children {
		settlements.WriteString(suggestionChild + string(children[i].Result.Outcome) + "\n")
	}
	outcome := string(memory.BlockOutcome) + suggestionLabel + string(attempt.Outcome.OrEmpty())
	if diagnostic != "" {
		outcome += suggestionLabel + suggestionText(diagnostic)
	}
	// Count the separators against the respective section budgets.
	return joinText(
		strings.TrimSpace(prose.String()),
		suggestionClip(strings.TrimSpace(transitions.String()), suggestionMarkersBytes-1),
		suggestionClip(strings.TrimSpace(settlements.String()), suggestionMarkersBytes-1),
		suggestionClip(outcome, suggestionOutcomeBytes-1),
	)
}

// suggestionText removes embedded media and workflow coordinates before truncation.
func suggestionText(text string) string {
	return workflowCoordinate.ReplaceAllString(texthygiene.SanitizeEmbedded(text), protocolOmitted)
}

// suggestionClip limits UTF-8 bytes without splitting a code point.
func suggestionClip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "")
}
