//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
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
