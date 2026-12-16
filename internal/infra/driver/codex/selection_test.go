//go:build !integration

package codex

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
)

// TestSavedSelections checks the documented override grammar and the original RPC priority.
func TestSavedSelections(t *testing.T) {
	t.Parallel()
	const model, qualified, effort = "gpt-5.4", "01-ai/yi-large", "high"
	// Arrange saved launch options with and without typed RPC model and effort.
	for _, tc := range []struct {
		name, rpcModel, rpcEffort, wantModel, wantThinking string
		args                                               []string
	}{
		{
			name: "RPC wins", rpcModel: "rpc-model", rpcEffort: "xhigh", wantModel: "rpc-model", wantThinking: "xhigh",
			args: []string{"-c", "model=" + model, "-c", "model_reasoning_effort=" + effort},
		},
		{
			name: "RPC wins over digit-leading qualified model", rpcModel: "rpc-model", rpcEffort: "",
			wantModel: "rpc-model", wantThinking: "",
			args: []string{"-c", "model=" + qualified},
		},
		{name: "no model or effort", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "", args: nil},
		{
			name: "split long and double quoted", rpcModel: "", rpcEffort: "", wantModel: model, wantThinking: effort,
			args: []string{"--config", `model="gpt-5.4"`, "--config", `model_reasoning_effort="high"`},
		},
		{
			name: "split short and bare", rpcModel: "", rpcEffort: "", wantModel: model, wantThinking: effort,
			args: []string{"-c", "model=" + model, "-c", "model_reasoning_effort=" + effort},
		},
		{
			name: "unquoted digit-leading qualified model", rpcModel: "", rpcEffort: "",
			wantModel: qualified, wantThinking: "",
			args: []string{"--config", "model=" + qualified},
		},
		{
			name: "quoted digit-leading qualified model", rpcModel: "", rpcEffort: "",
			wantModel: qualified, wantThinking: "",
			args: []string{"--config", `model="01-ai/yi-large"`},
		},
		{
			name: "joined short and literal", rpcModel: "", rpcEffort: "", wantModel: model, wantThinking: "medium",
			args: []string{`-cmodel='gpt-5.4'`, `-cmodel_reasoning_effort='medium'`},
		},
		{
			name: "attached long and escapes", rpcModel: "", rpcEffort: "",
			wantModel: "vendor/gpt-5.4", wantThinking: effort,
			args: []string{`--config=model="vendor\u002Fgpt-5.4"`, `--config=model_reasoning_effort="high"`},
		},
		{
			name: "same assignment in both forms", rpcModel: "", rpcEffort: "", wantModel: model, wantThinking: effort,
			args: []string{
				"-c=model=" + model, "--config", `model='gpt-5.4'`,
				"-c=model_reasoning_effort=" + effort, "--config", `model_reasoning_effort='high'`,
			},
		},
		{
			name: "conflicting assignments", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{
				"-c", "model=" + model, "--config=model=other",
				"-c", "model_reasoning_effort=" + effort, "--config=model_reasoning_effort=low",
			},
		},
		{
			name: "conflicting effort does not hide model", rpcModel: "", rpcEffort: "",
			wantModel: model, wantThinking: "",
			args: []string{
				"-c", "model=" + model,
				"-c", "model_reasoning_effort=" + effort, "-c", "model_reasoning_effort=low",
			},
		},
		{
			name: "RPC effort survives CLI model fallback", rpcModel: "", rpcEffort: effort,
			wantModel: model, wantThinking: effort,
			args: []string{"-c", "model=" + model},
		},
		{
			name: "RPC model survives CLI effort fallback", rpcModel: model, rpcEffort: "",
			wantModel: model, wantThinking: effort,
			args: []string{"-c", "model_reasoning_effort=" + effort},
		},
		{
			name: "uncertain scalar cannot confirm original", rpcModel: "", rpcEffort: "",
			wantModel: "", wantThinking: "",
			args: []string{"-c", "model=" + model, "-c", "model=42"},
		},
		{
			name: "nested model and effort are unrelated", rpcModel: "", rpcEffort: "",
			wantModel: "", wantThinking: "",
			args: []string{
				"--config", "profiles.test.model=" + model,
				"--config", "profiles.test.model_reasoning_effort=" + effort,
			},
		},
		{
			name: "nested assignment under model or effort makes the scalar uncertain", rpcModel: "", rpcEffort: "",
			wantModel: "", wantThinking: "",
			args: []string{
				"--config", `model="gpt-5.4"`, "-c", "model.name=other",
				"--config", `model_reasoning_effort="high"`, "-c", "model_reasoning_effort.mode=other",
			},
		},
		{
			name: "config-shaped value belongs to a different option", rpcModel: "", rpcEffort: "",
			wantModel: "", wantThinking: "",
			args: []string{"--cd", "--config=model=" + model},
		},
		{
			name: "other operands and positional text", rpcModel: "", rpcEffort: "",
			wantModel: "", wantThinking: "",
			args: []string{"-c", "fixture=model=gpt-5.4", "--model", model, "--", "--config=model=" + model},
		},
		{
			name: "end marker stops parsing", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--cd", "--", "-c", "model=" + model, "-c", "model_reasoning_effort=" + effort},
		},
		{
			name: "non-string date", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", "model=2026-01-01"},
		},
		{
			name: "non-string integer", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", "model=42", "--config", "model_reasoning_effort=42"},
		},
		{
			name: "non-string float", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", "model=1e-2"},
		},
		{
			name: "non-string boolean", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", "model=true", "--config", "model_reasoning_effort=true"},
		},
		{
			name: "non-string array", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", "model=[1]"},
		},
		{
			name: "incomplete qualified identifier", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", "model=01-ai/"},
		},
		{
			name: "ambiguous escaped value", rpcModel: "", rpcEffort: "", wantModel: "", wantThinking: "",
			args: []string{"--config", `model="gpt\x2d5.4"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := json.Marshal(launch.Snapshot{
				Executable:   "",
				ExtraArgs:    tc.args,
				Env:          nil,
				Mode:         "",
				Model:        tc.rpcModel,
				Effort:       tc.rpcEffort,
				Instructions: "",
			})
			require.NoError(t, err)

			// Act by reading the saved launch arguments and RPC settings.
			got, err := SavedSelections(driver.SavedLaunch{
				Snapshot:        data,
				HasManagedAgent: false,
			})

			// Assert that only the established model and thinking level are reported, without a made-up agent.
			require.NoError(t, err)
			require.Equal(t, driver.LaunchSelection{
				BackendAgent: "",
				Model:        tc.wantModel,
				Thinking:     tc.wantThinking,
			}, got)
		})
	}
}
