//go:build !integration

package launch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// TestAgentNamesFromArgs verifies that both CLI spellings select the supplied name when no role selects an agent.
func TestAgentNamesFromArgs(t *testing.T) {
	t.Parallel()

	// Arrange each supported spelling with a distinct native agent name.
	const (
		separateName = "reviewer"
		assignedName = "planner"
	)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "separate value", args: []string{agentFlag, separateName}, want: separateName},
		{name: "assigned value", args: []string{agentFlag + "=" + assignedName}, want: assignedName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by resolving the names without a role-selected agent.
			names := ExtractAgentNames("", tc.args)

			// Assert that only the name supplied in argv is returned.
			require.Equal(t, []string{tc.want}, names)
		})
	}
}

// TestSelections checks that a conflict or unrelated operand does not erase the other saved selections.
func TestSelections(t *testing.T) {
	t.Parallel()
	const agent, model, effort = "NamedReviewer", "fixture-model", "high"
	// Arrange role settings and explicit CLI choices with separate sources of uncertainty.
	for _, tc := range []struct {
		name, agent, model, effort, wantAgent, wantModel, wantThinking string
		args                                                           []string
	}{
		{
			name: "role agent with conflicting model", agent: agent, model: model, effort: effort,
			wantAgent: agent, wantModel: "", wantThinking: effort,
			args: []string{common.ModelFlag, "different"},
		},
		{
			name: "CLI agent selections conflict but model and effort are known", agent: "", model: model, effort: effort,
			wantAgent: "", wantModel: model, wantThinking: effort,
			args: []string{agentFlag, agent, agentFlag + "=different"},
		},
		{
			name: "CLI agent, model and effort", agent: "", model: "", effort: "",
			wantAgent: agent, wantModel: model, wantThinking: effort,
			args: []string{agentFlag + "=" + agent, common.ModelFlag, model, effortFlag, effort},
		},
		{
			name: "conflicting CLI effort does not hide agent or model", agent: agent, model: model, effort: effort,
			wantAgent: agent, wantModel: model, wantThinking: "",
			args: []string{effortFlag, "low"},
		},
		{
			name: "prompt operand is not an agent or effort selection", agent: "", model: model, effort: "",
			wantAgent: "", wantModel: model, wantThinking: "",
			args: []string{"-i", agentFlag, agent, "-i", effortFlag, effort},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by projecting the original selectors.
			got := ExtractSelections(tc.agent, tc.model, tc.effort, tc.args)

			// Assert that each fact is preserved or omitted independently.
			require.Equal(t, driver.LaunchSelection{
				BackendAgent: tc.wantAgent,
				Model:        tc.wantModel,
				Thinking:     tc.wantThinking,
			}, got)
		})
	}
}
