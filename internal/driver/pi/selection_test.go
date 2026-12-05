//go:build !integration

package pi

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// TestSavedSelections checks that provider, model and named-agent evidence stay independent.
func TestSavedSelections(t *testing.T) {
	t.Parallel()
	const agent, model, provider, full = "SubAgentAnalyst", "gpt-4o", "openai", "openai/gpt-4o"
	// Arrange saved arguments with unambiguous selections, conflicts and misleading operands.
	for _, tc := range []struct {
		name, agent, model string
		args               []string
	}{
		{
			name: "split provider", agent: agent, model: full,
			args: []string{argSubagent, agent, argModel, model, argProvider, provider},
		},
		{name: "qualified only", agent: "", model: full, args: []string{argModel, full}},
		{
			name: "already qualified with same provider", agent: "", model: full,
			args: []string{argModel, full, argProvider, provider},
		},
		{
			name: "qualified with inconclusive provider", agent: agent, model: "",
			args: []string{argModel, "other/gpt-4o", argProvider, provider, argSubagent, agent},
		},
		{
			name: "conflicting providers do not hide agent", agent: agent, model: "",
			args: []string{argModel, model, argProvider, provider, argProvider, "other", argSubagent, agent},
		},
		{
			name: "conflicting models do not hide agent", agent: agent, model: "",
			args: []string{argSubagent, agent, argModel, model, argModel, "other"},
		},
		{
			name: "conflicting agents do not hide model", agent: "", model: full,
			args: []string{argSubagent, agent, argSubagent + "=other", argModel, model, argProvider, provider},
		},
		{
			name: "missing extension value does not consume model flag", agent: "", model: model,
			args: []string{argSubagent, argModel, model},
		},
		{
			name: "literal option operands and positional text", agent: agent, model: model,
			args: []string{
				"--name", argProvider, argFork, argModel, argSubagent + "=" + agent, argModel, model,
				argEndOptions, argSubagent, "other", argProvider, "other",
			},
		},
		{
			name: "provider without a model", agent: agent, model: "",
			args: []string{argProvider, provider, argSubagent, agent},
		},
		{
			name: "provider pattern is not a bare model", agent: "", model: "",
			args: []string{argProvider, provider, argModel, "gpt-*"},
		},
		{
			name: "unestablished model syntax does not hide agent", agent: agent, model: "",
			args: []string{argModel + "=" + model, argSubagent, agent},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := json.Marshal(launchSnapshot{
				Executable: "",
				Args:       tc.args,
				Env:        nil,
			})
			require.NoError(t, err)

			// Act by interpreting the frozen arguments.
			got, err := SavedSelections(operator.SavedLaunch{
				Snapshot:        data,
				HasManagedAgent: false,
			})

			// Assert that only the established facts are reported.
			require.NoError(t, err)
			require.Equal(t, operator.LaunchSelection{
				BackendAgent: tc.agent,
				Model:        tc.model,
			}, got)
		})
	}
}
