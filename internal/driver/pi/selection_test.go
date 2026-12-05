//go:build !integration

package pi

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/driver/pi/launch"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// TestSavedSelections checks that provider, model and named-agent evidence stay independent.
func TestSavedSelections(t *testing.T) {
	t.Parallel()
	const (
		argSubagent   = launch.ArgSubagent
		argModel      = launch.ArgModel
		argProvider   = launch.ArgProvider
		argFork       = launch.ArgFork
		argEndOptions = launch.ArgEndOptions
	)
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
			data, err := json.Marshal(launch.Snapshot{
				Executable:          "",
				ExtraArgs:           tc.args,
				Env:                 nil,
				SessionDir:          "",
				Model:               "",
				Thinking:            "",
				Tools:               nil,
				ExcludeTools:        nil,
				UseAgent:            "",
				Instructions:        "",
				InstructionsFile:    "",
				ReplaceSystemPrompt: false,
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

	// Arrange structured role fields combined with extra_args provider qualification.
	structuredData, err := json.Marshal(launch.Snapshot{
		Executable:          "/usr/bin/pi",
		ExtraArgs:           []string{argProvider, provider},
		Env:                 nil,
		SessionDir:          "/tmp/pi-sessions",
		Model:               model,
		Thinking:            "high",
		Tools:               []string{"read_file"},
		ExcludeTools:        nil,
		UseAgent:            agent,
		Instructions:        "follow rules",
		InstructionsFile:    "",
		ReplaceSystemPrompt: false,
	})
	require.NoError(t, err)
	// Act by reading selections from the structured snapshot.
	got, err := SavedSelections(operator.SavedLaunch{
		Snapshot:        structuredData,
		HasManagedAgent: false,
	})
	// Assert both structured UseAgent and provider-qualified Model are reported.
	require.NoError(t, err)
	require.Equal(t, operator.LaunchSelection{
		BackendAgent: agent,
		Model:        full,
	}, got)

	// Arrange structured @file and flag-shaped UseAgent/Model values alone and followed by ExtraArgs selectors.
	for _, tc := range []struct {
		name      string
		useAgent  string
		model     string
		extraArgs []string
		wantAgent string
		wantModel string
	}{
		{
			name:      "structured file operand alone",
			useAgent:  "@agent-request.md",
			model:     "",
			extraArgs: nil,
			wantAgent: "",
			wantModel: "",
		},
		{
			name:      "structured file operand followed by named extra arg",
			useAgent:  "@agent-request.md",
			model:     "",
			extraArgs: []string{argSubagent, agent},
			wantAgent: "",
			wantModel: "",
		},
		{
			name:      "flag-shaped structured use_agent omitted",
			useAgent:  "--offline",
			model:     model,
			extraArgs: nil,
			wantAgent: "",
			wantModel: model,
		},
		{
			name:      "flag-shaped structured model omitted",
			useAgent:  agent,
			model:     "--thinking",
			extraArgs: nil,
			wantAgent: agent,
			wantModel: "",
		},
		{
			name:      "flag-shaped structured values followed by named extra args remain uncertain",
			useAgent:  "--offline",
			model:     "--thinking",
			extraArgs: []string{argSubagent, agent, argModel, model},
			wantAgent: "",
			wantModel: "",
		},
		{
			name:      "end-of-options delimiter in structured use_agent stops parsing before extra_args",
			useAgent:  argEndOptions,
			model:     "",
			extraArgs: []string{argModel, "extra-model"},
			wantAgent: "",
			wantModel: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, marshalErr := json.Marshal(launch.Snapshot{
				Executable:          "/usr/bin/pi",
				ExtraArgs:           tc.extraArgs,
				Env:                 nil,
				SessionDir:          "",
				Model:               tc.model,
				Thinking:            "",
				Tools:               nil,
				ExcludeTools:        nil,
				UseAgent:            tc.useAgent,
				Instructions:        "",
				InstructionsFile:    "",
				ReplaceSystemPrompt: false,
			})
			require.NoError(t, marshalErr)
			// Act by reading selections from the structured snapshot.
			sel, selErr := SavedSelections(operator.SavedLaunch{
				Snapshot:        data,
				HasManagedAgent: false,
			})
			// Assert ambiguous structured values are omitted even when ExtraArgs also supplies selectors.
			require.NoError(t, selErr)
			require.Equal(t, operator.LaunchSelection{
				BackendAgent: tc.wantAgent,
				Model:        tc.wantModel,
			}, sel)
		})
	}
}
