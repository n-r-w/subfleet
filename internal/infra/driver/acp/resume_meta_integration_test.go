//go:build integration

package acp_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestResumeSessionMetaPolicy verifies generic sends advertised _meta on cold resume while Antigravity omits it.
func TestResumeSessionMetaPolicy(t *testing.T) {
	t.Parallel()

	// Arrange a fake ACP CLI that records the session/resume params JSON to a file.
	dir := t.TempDir()
	genericCapture := filepath.Join(dir, "generic-resume.json")
	agyCapture := filepath.Join(dir, "agy-resume.json")
	bin := filepath.Join(dir, "resume-meta-peer")
	const script = `#!/bin/sh
set -eu
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  echo "antigravity CLI version: 1.5.25"
  exit 0
fi
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      printf '%s%s%s\n' \
        '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":' \
        '{"loadSession":true,"sessionCapabilities":{"resume":{}},"_meta":' \
        '{"systemPrompt":{"append":true},"antigravity":{"systemPrompt":{"append":true}}}}}}'
      ;;
    *'"method":"session/resume"'*)
      printf '%s\n' "$line" > "$RESUME_CAPTURE"
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"saved-1",' \
        '"configOptions":[{"id":"model","category":"model","currentValue":"m1"}]}}'
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic:     generic.Registration(),
		driver.Antigravity: antigravity.Registration(filepath.Join(dir, "acp-logs")),
	}, "test")

	// Act 1: Cold resume on generic profile with advertised _meta.systemPrompt.append.
	genericSnap, err := json.Marshal(acp.LaunchSnapshot{
		Profile:      driver.Generic,
		Executable:   bin,
		ExtraArgs:    nil,
		Env:          map[string]string{"RESUME_CAPTURE": genericCapture},
		Model:        "",
		Thinking:     "",
		Mode:         "",
		Instructions: "Generic standing rules.",
		ManagedAgent: "",
		BackendSettings: []byte(
			`{"startup_retry":{"max_attempts":1,"initial_delay_seconds":0.01,"multiplier":1,"timeout_seconds":5}}`,
		),
		RoleSettings: nil,
	})
	require.NoError(t, err)
	genReq := executionuc.LaunchRequest{
		AttemptID:   71,
		ID:          "sess-gen-resume",
		PhysicalCWD: dir,
		Agent:       "worker",
		Depth:       1,
		Epoch:       1,
		BackendID:   "saved-1",
		Observation: "",
	}
	hGen, err := svc.Launch(t.Context(), executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        generic.HandlerID,
		InstalledVersion: "",
		Snapshot:         genericSnap,
		ManagedAgent:     "",
	}, genReq, acp.AllowPreparation(t))
	require.NoError(t, err)
	require.NoError(t, hGen.ConfirmResume(t.Context(), genReq))
	require.NoError(t, hGen.Close())

	// Assert generic cold resume included _meta.systemPrompt.append.
	genBytes, err := os.ReadFile(genericCapture)
	require.NoError(t, err)
	require.Contains(t, string(genBytes), `"_meta":{"systemPrompt":{"append":"Generic standing rules."}}`)

	// Act 2: Cold resume on Antigravity profile with advertised _meta.antigravity.systemPrompt.append.
	agySnap, err := json.Marshal(acp.LaunchSnapshot{
		Profile:      driver.Antigravity,
		Executable:   bin,
		ExtraArgs:    nil,
		Env:          map[string]string{"RESUME_CAPTURE": agyCapture},
		Model:        "",
		Thinking:     "",
		Mode:         "",
		Instructions: "Antigravity standing rules.",
		ManagedAgent: "",
		BackendSettings: []byte(
			`{"startup_retry":{"max_attempts":1,"initial_delay_seconds":0.01,"multiplier":1,"timeout_seconds":5}}`,
		),
		RoleSettings: nil,
	})
	require.NoError(t, err)
	agyReq := executionuc.LaunchRequest{
		AttemptID:   71,
		ID:          "sess-agy-resume",
		PhysicalCWD: dir,
		Agent:       "worker",
		Depth:       1,
		Epoch:       1,
		BackendID:   "saved-1",
		Observation: "",
	}
	hAgy, err := svc.Launch(t.Context(), executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        antigravity.HandlerID,
		InstalledVersion: "1.5.25",
		Snapshot:         agySnap,
		ManagedAgent:     "",
	}, agyReq, acp.AllowPreparation(t))
	require.NoError(t, err)
	require.NoError(t, hAgy.ConfirmResume(t.Context(), agyReq))
	require.NoError(t, hAgy.Close())

	// Assert Antigravity cold resume omitted _meta and did not duplicate standing instructions.
	agyBytes, err := os.ReadFile(agyCapture)
	require.NoError(t, err)
	require.NotContains(t, string(agyBytes), `"_meta"`)
	require.NotContains(t, string(agyBytes), "Antigravity standing rules.")
}
