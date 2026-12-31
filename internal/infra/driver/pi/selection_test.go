//go:build !integration

package pi

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
)

// TestSavedSelections checks that provider, model and named-agent evidence stay independent.
func TestSavedSelections(t *testing.T) {
	t.Parallel()
	const (
		argSubagent   = launch.ArgSubagent
		argModel      = launch.ArgModel
		argProvider   = launch.ArgProvider
		argThinking   = launch.ArgThinking
		argFork       = launch.ArgFork
		argEndOptions = launch.ArgEndOptions
	)
	const agent, model, provider, full, thinking = "SubAgentAnalyst", "gpt-4o", "openai", "openai/gpt-4o", "high"
	// Arrange saved arguments with unambiguous selections, conflicts and misleading operands.
	for _, tc := range []struct {
		name, agent, model, thinking string
		args                         []string
	}{
		{
			name: "split provider", agent: agent, model: full, thinking: thinking,
			args: []string{argSubagent, agent, argModel, model, argProvider, provider, argThinking, thinking},
		},
		{name: "qualified only", agent: "", model: full, thinking: "", args: []string{argModel, full}},
		{
			name: "already qualified with same provider", agent: "", model: full, thinking: "",
			args: []string{argModel, full, argProvider, provider},
		},
		{
			name: "qualified with inconclusive provider", agent: agent, model: "", thinking: "",
			args: []string{argModel, "other/gpt-4o", argProvider, provider, argSubagent, agent},
		},
		{
			name: "conflicting providers do not hide agent", agent: agent, model: "", thinking: "",
			args: []string{argModel, model, argProvider, provider, argProvider, "other", argSubagent, agent},
		},
		{
			name: "conflicting models do not hide agent", agent: agent, model: "", thinking: "",
			args: []string{argSubagent, agent, argModel, model, argModel, "other"},
		},
		{
			name: "conflicting agents do not hide model", agent: "", model: full, thinking: "",
			args: []string{argSubagent, agent, argSubagent + "=other", argModel, model, argProvider, provider},
		},
		{
			name: "conflicting thinking does not hide agent or model", agent: agent, model: model, thinking: "",
			args: []string{argSubagent, agent, argModel, model, argThinking, thinking, argThinking, "low"},
		},
		{
			name: "unestablished thinking syntax does not hide model", agent: "", model: model, thinking: "",
			args: []string{argThinking + "=" + thinking, argModel, model},
		},
		{
			name: "missing extension value does not consume model flag", agent: "", model: model, thinking: "",
			args: []string{argSubagent, argModel, model},
		},
		{
			name: "literal option operands and positional text", agent: agent, model: model, thinking: "",
			args: []string{
				"--name", argProvider, argFork, argModel, argSubagent + "=" + agent, argModel, model,
				argEndOptions, argSubagent, "other", argProvider, "other", argThinking, thinking,
			},
		},
		{
			name: "provider without a model", agent: agent, model: "", thinking: "",
			args: []string{argProvider, provider, argSubagent, agent},
		},
		{
			name: "provider pattern is not a bare model", agent: "", model: "", thinking: "",
			args: []string{argProvider, provider, argModel, "gpt-*"},
		},
		{
			name: "unestablished model syntax does not hide agent", agent: agent, model: "", thinking: "",
			args: []string{argModel + "=" + model, argSubagent, agent},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := json.Marshal(launch.Snapshot{
				Executable:          "",
				ExtraArgs:           tc.args,
				ManagedExtensions:   nil,
				Env:                 nil,
				SessionDir:          "",
				Model:               "",
				Thinking:            "",
				HasTools:            false,
				Tools:               nil,
				ExcludeTools:        nil,
				UseAgent:            "",
				Instructions:        "",
				InstructionsFile:    "",
				ReplaceSystemPrompt: false,
			})
			require.NoError(t, err)

			// Act by interpreting the frozen arguments.
			got, err := SavedSelections(driver.SavedLaunch{
				Snapshot:        data,
				HasManagedAgent: false,
			})

			// Assert that only the established facts are reported.
			require.NoError(t, err)
			require.Equal(t, driver.LaunchSelection{
				BackendAgent: tc.agent,
				Model:        tc.model,
				Thinking:     tc.thinking,
			}, got)
		})
	}

	// Arrange structured role fields combined with extra_args provider qualification.
	structuredData, err := json.Marshal(launch.Snapshot{
		Executable:          "/usr/bin/pi",
		ExtraArgs:           []string{argProvider, provider},
		ManagedExtensions:   nil,
		Env:                 nil,
		SessionDir:          "/tmp/pi-sessions",
		Model:               model,
		Thinking:            "high",
		HasTools:            false,
		Tools:               []string{"read_file"},
		ExcludeTools:        nil,
		UseAgent:            agent,
		Instructions:        "follow rules",
		InstructionsFile:    "",
		ReplaceSystemPrompt: false,
	})
	require.NoError(t, err)
	// Act by reading selections from the structured snapshot.
	got, err := SavedSelections(driver.SavedLaunch{
		Snapshot:        structuredData,
		HasManagedAgent: false,
	})
	// Assert structured UseAgent, provider-qualified Model, and Thinking are reported.
	require.NoError(t, err)
	require.Equal(t, driver.LaunchSelection{
		BackendAgent: agent,
		Model:        full,
		Thinking:     thinking,
	}, got)

	// Arrange structured @file and flag-shaped UseAgent/Model/Thinking values alone and followed by ExtraArgs selectors.
	for _, tc := range []struct {
		name         string
		useAgent     string
		model        string
		thinking     string
		extraArgs    []string
		wantAgent    string
		wantModel    string
		wantThinking string
	}{
		{
			name:         "structured file operand alone",
			useAgent:     "@agent-request.md",
			model:        "",
			thinking:     "",
			extraArgs:    nil,
			wantAgent:    "",
			wantModel:    "",
			wantThinking: "",
		},
		{
			name:         "structured file operand followed by named extra arg",
			useAgent:     "@agent-request.md",
			model:        "",
			thinking:     "",
			extraArgs:    []string{argSubagent, agent},
			wantAgent:    "",
			wantModel:    "",
			wantThinking: "",
		},
		{
			name:         "flag-shaped structured use_agent omitted",
			useAgent:     "--offline",
			model:        model,
			thinking:     "",
			extraArgs:    nil,
			wantAgent:    "",
			wantModel:    model,
			wantThinking: "",
		},
		{
			name:         "flag-shaped structured model omitted",
			useAgent:     agent,
			model:        "--thinking",
			thinking:     "",
			extraArgs:    nil,
			wantAgent:    agent,
			wantModel:    "",
			wantThinking: "",
		},
		{
			name:         "flag-shaped structured thinking omitted without hiding model",
			useAgent:     "",
			model:        model,
			thinking:     "--offline",
			extraArgs:    nil,
			wantAgent:    "",
			wantModel:    model,
			wantThinking: "",
		},
		{
			name:         "structured thinking conflicting with extra_args thinking is omitted",
			useAgent:     "",
			model:        model,
			thinking:     thinking,
			extraArgs:    []string{argThinking, "low"},
			wantAgent:    "",
			wantModel:    model,
			wantThinking: "",
		},
		{
			name:         "flag-shaped structured values followed by named extra args remain uncertain",
			useAgent:     "--offline",
			model:        "--thinking",
			thinking:     "",
			extraArgs:    []string{argSubagent, agent, argModel, model},
			wantAgent:    "",
			wantModel:    "",
			wantThinking: "",
		},
		{
			name:         "end-of-options delimiter in structured use_agent stops parsing before extra_args",
			useAgent:     argEndOptions,
			model:        "",
			thinking:     "",
			extraArgs:    []string{argModel, "extra-model"},
			wantAgent:    "",
			wantModel:    "",
			wantThinking: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, marshalErr := json.Marshal(launch.Snapshot{
				Executable:          "/usr/bin/pi",
				ExtraArgs:           tc.extraArgs,
				ManagedExtensions:   nil,
				Env:                 nil,
				SessionDir:          "",
				Model:               tc.model,
				Thinking:            tc.thinking,
				HasTools:            false,
				Tools:               nil,
				ExcludeTools:        nil,
				UseAgent:            tc.useAgent,
				Instructions:        "",
				InstructionsFile:    "",
				ReplaceSystemPrompt: false,
			})
			require.NoError(t, marshalErr)
			// Act by reading selections from the structured snapshot.
			sel, selErr := SavedSelections(driver.SavedLaunch{
				Snapshot:        data,
				HasManagedAgent: false,
			})
			// Assert ambiguous structured values are omitted even when ExtraArgs also supplies selectors.
			require.NoError(t, selErr)
			require.Equal(t, driver.LaunchSelection{
				BackendAgent: tc.wantAgent,
				Model:        tc.wantModel,
				Thinking:     tc.wantThinking,
			}, sel)
		})
	}
}
