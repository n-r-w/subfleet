package codex

import (
	"encoding/json/v2"
	"strings"
)

const (
	finalAnswer   = "final_answer" // finalAnswer identifies the explicit terminal assistant answer.
	itemsUnloaded = "notLoaded"    // itemsUnloaded identifies a terminal without loaded items.
)

// answerText retains eligible messages without letting fallback text replace an explicit answer.
type answerText struct {
	final    string
	unphased string
}

// record retains the most recent nonblank assistant text of an eligible phase.
func (a *answerText) record(item nativeItem) {
	if item.Type != agentMessage || strings.TrimSpace(item.Text) == "" {
		return
	}
	switch item.Phase {
	case finalAnswer:
		a.final = item.Text
	case "":
		a.unphased = item.Text
	}
}

// response selects an explicit final answer before the unphased fallback.
func (a answerText) response() string {
	if a.final != "" {
		return a.final
	}
	return a.unphased
}

// answer chooses from live items and, for an unpartitioned turn, a loaded terminal snapshot.
func (t observedTurn) answer(terminal nativeTurn) string {
	answer := t.text
	if !t.partitioned && terminal.ItemsView != itemsUnloaded {
		for _, raw := range terminal.Items {
			var item nativeItem
			if json.Unmarshal(raw, &item) == nil {
				answer.record(item)
			}
		}
	}
	return answer.response()
}
