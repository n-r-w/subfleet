//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
)

// TestAgentNamesFromArgs verifies that both CLI spellings select the supplied name when no role selects an agent.
func TestAgentNamesFromArgs(t *testing.T) {
	t.Parallel()

	// Arrange each supported spelling with a distinct native agent name.
	const (
		option       = "--agent"
		separateName = "reviewer"
		assignedName = "planner"
	)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "separate value", args: []string{option, separateName}, want: separateName},
		{name: "assigned value", args: []string{option + "=" + assignedName}, want: assignedName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by resolving the names without a role-selected agent.
			names := (Profile{}).AgentNames("", tc.args)

			// Assert that only the name supplied in argv is returned.
			require.Equal(t, []string{tc.want}, names)
		})
	}
}

// TestSelections checks that a conflict or unrelated operand does not erase the other saved selection.
func TestSelections(t *testing.T) {
	t.Parallel()
	const agent, model = "NamedReviewer", "fixture-model"
	// Arrange role settings and explicit CLI choices with separate sources of uncertainty.
	for _, tc := range []struct {
		name, agent, model, wantAgent, wantModel string
		args                                     []string
	}{
		{
			name: "role agent with conflicting model", agent: agent, model: model, wantAgent: agent, wantModel: "",
			args: []string{common.ModelFlag, "different"},
		},
		{
			name: "CLI agent selections conflict but model is known", agent: "", model: model, wantAgent: "", wantModel: model,
			args: []string{agentFlag, agent, agentFlag + "=different"},
		},
		{
			name: "CLI agent and model", agent: "", model: "", wantAgent: agent, wantModel: model,
			args: []string{agentFlag + "=" + agent, common.ModelFlag, model},
		},
		{
			name: "prompt operand is not an agent selection", agent: "", model: model, wantAgent: "", wantModel: model,
			args: []string{"-i", agentFlag, agent},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by projecting the two original selectors.
			gotAgent, gotModel := (Profile{}).Selections(tc.agent, tc.model, tc.args)

			// Assert that each fact is preserved or omitted independently.
			require.Equal(t, tc.wantAgent, gotAgent)
			require.Equal(t, tc.wantModel, gotModel)
		})
	}
}
