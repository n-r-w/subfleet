//go:build integration

package acp_test

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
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
  echo "antigravity CLI version: 1.6.6"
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
		AttemptID:    71,
		ID:           "sess-gen-resume",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "saved-1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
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
		AttemptID:    71,
		ID:           "sess-agy-resume",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "saved-1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	hAgy, err := svc.Launch(t.Context(), executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        antigravity.HandlerID,
		InstalledVersion: "1.6.6",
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

// TestManagedOpenWithManagedAgentDeliveryAndResume checks that a managed Antigravity ACP chat with a materialized
// definition passes --agent, restores missing .md files on resume, omits _meta append, and avoids duplicating
// static instructions into prompt blocks on both fresh open and cold resume.
func TestManagedOpenWithManagedAgentDeliveryAndResume(t *testing.T) {
	t.Parallel()

	// Arrange a fake Antigravity ACP peer that records argv, session/new, session/resume, and session/prompt frames.
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, "agents")
	argsLog := filepath.Join(dir, "argv.log")
	openLog := filepath.Join(dir, "open.log")
	promptLog := filepath.Join(dir, "prompt.log")
	bin := filepath.Join(dir, "managed-agent-peer")
	const script = `#!/bin/sh
set -eu
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  echo "antigravity CLI version: 1.6.6"
  exit 0
fi
printf '%s\n' "$*" >> "$ARGS_LOG"
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      printf '%s%s%s\n' \
        '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":' \
        '{"loadSession":true,"sessionCapabilities":{"resume":{}},"_meta":' \
        '{"antigravity":{"systemPrompt":{"append":true}}}}}}'
      ;;
    *'"method":"session/new"'*)
      printf '%s\n' "$line" >> "$OPEN_LOG"
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"managed-1",' \
        '"configOptions":[{"id":"model","category":"model","currentValue":"m1"}]}}'
      ;;
    *'"method":"session/resume"'*)
      printf '%s\n' "$line" >> "$OPEN_LOG"
      printf '%s%s\n' \
        '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"managed-1",' \
        '"configOptions":[{"id":"model","category":"model","currentValue":"m1"}]}}'
      ;;
    *'"method":"session/prompt"'*)
      printf '%s\n' "$line" >> "$PROMPT_LOG"
      req_id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$req_id"
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: antigravity.Registration(filepath.Join(dir, "acp-logs")),
	}, "test")

	backendSettings, err := json.Marshal(map[string]any{
		"agents_dir": agentsDir,
		"startup_retry": map[string]any{
			"max_attempts": 1, "initial_delay_seconds": 0.01, "multiplier": 1, "timeout_seconds": 5,
		},
	})
	require.NoError(t, err)
	const staticInstructions = "STATIC_ORCH_POLICY_MARKER"
	cfg := policy.Config{
		Memory:               policy.MemoryConfig{},
		Port:                 0,
		Web:                  policy.WebConfig{},
		MaxDepth:             0,
		IdleTTLSeconds:       0,
		LogLevel:             "",
		LogMaxSizeMiB:        0,
		LogMaxArchives:       0,
		AutoArchiveAfterDays: 0,
		StateDir:             "",
		WorktreesDir:         "",
		WorktreeBranchPrefix: "",
		Backends: map[string]policy.Backend{
			"agy": {
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       bin,
				ExtraArgs: nil,
				Env: map[string]string{
					"ARGS_LOG":   argsLog,
					"OPEN_LOG":   openLog,
					"PROMPT_LOG": promptLog,
				},
				Settings: backendSettings,
			},
		},
		Agents: nil,
		ManagedOrchestrators: map[string]policy.ManagedOrchestrator{
			"daily": {
				Backend:        "agy",
				Model:          "",
				Thinking:       "",
				Instructions:   staticInstructions,
				Tools:          mo.Some([]string{"read_file", "edit_file"}),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
		},
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              policy.Permissions{},
	}

	defs, err := svc.Materialize(t.Context(), cfg)
	require.NoError(t, err)
	rawDef := defs.Orchestrators["daily"]
	require.NotEmpty(t, rawDef)
	def, err := manageddef.DecodeManagedDefinition("subfleet-acp-", rawDef)
	require.NoError(t, err)

	// Act 1: PrepareManaged, OpenManaged (fresh), and Submit a managed prompt.
	prepared, err := svc.PrepareManaged(t.Context(), executionuc.ManagedSettings{
		Choice:         cfg.ManagedOrchestrators["daily"],
		Backend:        cfg.Backends["agy"],
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   rawDef,
		LaunchOverride: mo.None[chat.Selection](),
	}, dir)
	require.NoError(t, err)

	openManagedTurn := func(
		launch executionuc.PreparedLaunch, backendID string, epoch uint64, attemptID int64, userText string,
	) {
		events := make(chan executionuc.DriverEvent, 64)
		settled := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				if ev.Kind == executionuc.TurnSettled {
					close(settled)
				}
			}
		}()
		h, openErr := svc.OpenManaged(t.Context(), launch, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "managed-chat-1",
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        epoch,
				AttemptID:    attemptID,
				BackendID:    backendID,
				Observation:  "",
				SessionUsage: mo.None[execution.SessionUsage](),
			},
			Proof:      "proof-1",
			RetryProof: nil,
			ListedTools: func(context.Context) ([]string, error) {
				return []string{"init"}, nil
			},
			Guidance:       "dynamic guidance",
			LaunchOverride: mo.None[chat.Selection](),
		}, events)
		require.NoError(t, openErr)
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: attemptID,
			Text:      userText,
			Context:   "DYNAMIC_WORKFLOW_CONTEXT",
		}, false))
		<-settled
		require.NoError(t, h.Close())
		close(events)
		<-done
	}

	openManagedTurn(prepared, "", 1, 1, "first turn")

	// Act 2: Remove the .md file from disk, rebind via PrepareResume, then cold-resume and submit a second turn.
	require.NoError(t, os.Remove(def.Path()))
	resumed, err := svc.PrepareResume(t.Context(), prepared, dir)
	require.NoError(t, err)
	openManagedTurn(resumed, "managed-1", 2, 2, "resumed turn")

	// Assert the .md file was restored on resume with the expected frontmatter tools and static instructions.
	restoredBytes, err := os.ReadFile(def.Path())
	require.NoError(t, err)
	require.Contains(t, string(restoredBytes), "read_file")
	require.Contains(t, string(restoredBytes), staticInstructions)

	// Assert both fresh and resumed spawns passed --agent <managed-name>.
	argsLines := strings.Split(strings.TrimSpace(mustReadFile(t, argsLog)), "\n")
	require.Len(t, argsLines, 2)
	for _, line := range argsLines {
		require.Contains(t, line, "--agent "+def.Name)
	}

	// Assert neither session/new nor session/resume sent _meta.antigravity.systemPrompt.append.
	openText := mustReadFile(t, openLog)
	require.NotContains(t, openText, `"_meta"`)
	require.NotContains(t, openText, staticInstructions)

	// Assert neither fresh nor resumed session/prompt duplicated static instructions while keeping dynamic context.
	promptLines := strings.Split(strings.TrimSpace(mustReadFile(t, promptLog)), "\n")
	require.Len(t, promptLines, 2)
	for _, line := range promptLines {
		require.Contains(t, line, "DYNAMIC_WORKFLOW_CONTEXT")
		require.NotContains(t, line, staticInstructions)
	}
}

// mustReadFile reads a test capture file or fails the test immediately.
func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}
