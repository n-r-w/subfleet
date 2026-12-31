package execution

import "slices"

// NestedTool is one observation inside a parent invocation, keyed by native child ID.
type NestedTool struct {
	ID      string `json:"id"`                // Native identity within the script.
	Name    string `json:"name"`              // Executed tool.
	Command string `json:"command,omitempty"` // Shell command or other input subject.
	Done    bool   `json:"done"`              // A terminal result has been observed.
	Failed  bool   `json:"failed"`            // Terminal execution failed.
	Output  string `json:"output,omitempty"`  // Display result.
	Raw     string `json:"raw,omitempty"`     // Native input or result for diagnostics.
}

// NestedTools retains child invocation order independently of completion order.
type NestedTools []NestedTool

// Apply incorporates a terminal observation without mutating earlier snapshots.
func (tools NestedTools) Apply(child NestedTool) NestedTools {
	next := slices.Clone(tools)
	for i, current := range next {
		if current.ID == child.ID {
			child.Command = current.Command
			next[i] = child
			return next
		}
	}
	return append(next, child)
}
