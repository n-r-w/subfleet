//go:build !integration

package codex

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/driver/codex/launch"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// TestSavedSelections checks the documented override grammar and the original RPC priority.
func TestSavedSelections(t *testing.T) {
	t.Parallel()
	const model, qualified = "gpt-5.4", "01-ai/yi-large"
	// Arrange saved launch options with and without a typed RPC model.
	for _, tc := range []struct {
		name, rpc, want string
		args            []string
	}{
		{name: "RPC wins", rpc: "rpc-model", want: "rpc-model", args: []string{"-c", "model=" + model}},
		{
			name: "RPC wins over digit-leading qualified model", rpc: "rpc-model", want: "rpc-model",
			args: []string{"-c", "model=" + qualified},
		},
		{name: "no model", rpc: "", want: "", args: nil},
		{name: "split long and double quoted", rpc: "", want: model, args: []string{"--config", `model="gpt-5.4"`}},
		{name: "split short and bare", rpc: "", want: model, args: []string{"-c", "model=" + model}},
		{
			name: "unquoted digit-leading qualified model", rpc: "", want: qualified,
			args: []string{"--config", "model=" + qualified},
		},
		{
			name: "quoted digit-leading qualified model", rpc: "", want: qualified,
			args: []string{"--config", `model="01-ai/yi-large"`},
		},
		{name: "joined short and literal", rpc: "", want: model, args: []string{`-cmodel='gpt-5.4'`}},
		{
			name: "attached long and escapes", rpc: "", want: "vendor/gpt-5.4",
			args: []string{`--config=model="vendor\u002Fgpt-5.4"`},
		},
		{
			name: "same assignment in both forms", rpc: "", want: model,
			args: []string{"-c=model=" + model, "--config", `model='gpt-5.4'`},
		},
		{name: "conflicting assignments", rpc: "", want: "", args: []string{"-c", "model=" + model, "--config=model=other"}},
		{
			name: "uncertain scalar cannot confirm original", rpc: "", want: "",
			args: []string{"-c", "model=" + model, "-c", "model=42"},
		},
		{name: "nested model is unrelated", rpc: "", want: "", args: []string{"--config", "profiles.test.model=" + model}},
		{
			name: "nested assignment under model makes the scalar uncertain", rpc: "", want: "",
			args: []string{"--config", `model="gpt-5.4"`, "-c", "model.name=other"},
		},
		{
			name: "config-shaped value belongs to a different option", rpc: "", want: "",
			args: []string{"--cd", "--config=model=" + model},
		},
		{
			name: "other operands and positional text", rpc: "", want: "",
			args: []string{"-c", "fixture=model=gpt-5.4", "--model", model, "--", "--config=model=" + model},
		},
		{name: "end marker stops parsing", rpc: "", want: "", args: []string{"--cd", "--", "-c", "model=" + model}},
		{name: "non-string date", rpc: "", want: "", args: []string{"--config", "model=2026-01-01"}},
		{name: "non-string integer", rpc: "", want: "", args: []string{"--config", "model=42"}},
		{name: "non-string float", rpc: "", want: "", args: []string{"--config", "model=1e-2"}},
		{name: "non-string boolean", rpc: "", want: "", args: []string{"--config", "model=true"}},
		{name: "non-string array", rpc: "", want: "", args: []string{"--config", "model=[1]"}},
		{name: "incomplete qualified identifier", rpc: "", want: "", args: []string{"--config", "model=01-ai/"}},
		{name: "ambiguous escaped value", rpc: "", want: "", args: []string{"--config", `model="gpt\x2d5.4"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := json.Marshal(launch.Snapshot{
				Executable:   "",
				ExtraArgs:    tc.args,
				Env:          nil,
				Mode:         "",
				Model:        tc.rpc,
				Effort:       "",
				Instructions: "",
			})
			require.NoError(t, err)

			// Act by reading the saved launch arguments and RPC settings.
			got, err := SavedSelections(operator.SavedLaunch{
				Snapshot:        data,
				HasManagedAgent: false,
			})

			// Assert that only the established model is reported, without a made-up agent.
			require.NoError(t, err)
			require.Equal(t, operator.LaunchSelection{
				BackendAgent: "",
				Model:        tc.want,
			}, got)
		})
	}
}
