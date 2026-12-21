//go:build !integration

package render

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestRenderWaitTargetLabels verifies that both wait views identify siblings and keep unique roles concise.
func TestRenderWaitTargetLabels(t *testing.T) {
	t.Parallel()
	const firstID, secondID, coder, investigator = "sf-1", "sf-2", "coder", "investigator"
	for _, tc := range []struct {
		name, secondRole, completedID, inactiveID, wantResult, wantInactive string
	}{
		{
			name: "unique roles", secondRole: investigator, completedID: firstID, inactiveID: secondID,
			wantResult: "coder: completed", wantInactive: "investigator",
		},
		{
			name: "first sibling completed", secondRole: coder, completedID: firstID, inactiveID: secondID,
			wantResult: "sf-1 (coder): completed", wantInactive: "sf-2 (coder)",
		},
		{
			name: "second sibling completed", secondRole: coder, completedID: secondID, inactiveID: firstID,
			wantResult: "sf-2 (coder): completed", wantInactive: "sf-1 (coder)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a mixed wait with a repeated target ID and a known coder outside the call.
			roles := map[string]string{firstID: coder, secondID: tc.secondRole, "sf-3": coder}
			entry := viewdata.Entry{
				Kind:         viewdata.SubagentEntry,
				Title:        "",
				Settlement:   "",
				Detail:       "",
				Result:       "",
				Args:         nil,
				WorkflowCall: mo.None[viewdata.WorkflowCall](),
				Workflow:     mo.None[viewdata.WorkflowEvent](),
				Subagent: mo.Some(viewdata.SubagentCall{
					Op:             viewdata.SubagentOpWait,
					State:          viewdata.SubagentSucceeded,
					Subagent:       "",
					SessionID:      "",
					SessionIDs:     []string{firstID, secondID, firstID},
					Description:    "",
					CWD:            "",
					Prompt:         "",
					Message:        "",
					TimeoutSeconds: mo.None[float64](),
					RawResult:      "",
					ErrorText:      "",
					InitSubagents:  nil,
					InitWorkflows:  nil,
					ListParsed:     false,
					ListItems:      nil,
					StartedID:      "",
					WaitParsed:     true,
					WaitTimeout:    false,
					WaitResults: []viewdata.SubagentWaitResult{
						{
							ID:        tc.completedID,
							Outcome:   subagentOutcomeOK,
							StoppedBy: mo.None[string](),
							Response:  mo.None[string](),
						},
					},
					WaitInactiveSessionIDs: []string{tc.inactiveID},
					StatusParsed:           false,
					Sessions:               nil,
					StopOutcome:            "",
				}),
				Hidden: false,
				Status: viewdata.StatusSuccess,
			}
			colors := testRenderTheme(t)

			// Act by rendering the same entry in both modes.
			collapsed := visibleRows(Entry(&entry, 100, false, nil, colors, roles))
			expanded := visibleRows(Entry(&entry, 100, true, nil, colors, roles))

			// Assert the exact labels attached to the completed outcome and inactive list.
			require.Contains(t, collapsed, "subagent_wait · "+tc.wantResult+" · inactive: "+tc.wantInactive+"\n")
			require.Contains(t, expanded, "Inactive: "+tc.wantInactive+"\n")
			require.Contains(t, expanded, " "+tc.wantResult+"\n")
		})
	}
}
