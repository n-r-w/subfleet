//go:build integration

package app

import (
	"encoding/json/v2"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	model "github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// TestManagedCatalogReload checks atomic launch choices and policy across real daemon reloads.
func TestManagedCatalogReload(t *testing.T) {
	t.Parallel()

	// Arrange a daemon with no authored choices.
	path := filepath.Join(t.TempDir(), "config.yaml")
	load := func() (config.Config, error) { return LoadConfig(path) }
	const base = "backends: {local: {type: pi, bin: unavailable-cli}}\n"
	require.NoError(t, os.WriteFile(path, []byte(base), 0o600))
	cfg, err := load()
	require.NoError(t, err)
	service := catalog.New(cfg, nil)
	lifecycle, err := daemon.New(
		t.Context(),
		cfg,
		load,
		service,
		nil,
		nil,
		new(slog.LevelVar),
		func() {},
		nil,
		nil,
		nil,
		nil,
	)
	require.NoError(t, err)

	// Act and assert omission creates no implicit choices.
	empty := service.LaunchOptions()
	require.Empty(t, empty.Names)
	_, _, err = service.ManagedLaunch("local", empty.Revision, "")
	require.Error(t, err)

	// Arrange two choices and a same-named role with different grants.
	flows := filepath.Join(filepath.Dir(path), "flows")
	require.NoError(t, os.Mkdir(flows, 0o700))
	const graph = "description: Review\nstages: [{id: work, initial: true, final: true, goal: Review, prompt: Check}]"
	for _, name := range []string{"audit.yml", "worker.yml"} {
		require.NoError(t, os.WriteFile(filepath.Join(flows, name), []byte(graph), 0o600))
	}
	const choices = `workflows_dir: flows
agents: {review: {backend: local, description: Worker, workflows: [worker], max_wait_seconds: 300}}
orchestrator:
  agents: [review]
  workflows: [audit]
  instructions: Shared
  managed:
    review:
      backend: local
      model: small
      thinking: high
      instructions: Extra
      instructions_file: extra.md
      max_wait_seconds: 240
    coding: {backend: local}
`
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), "extra.md"), []byte(" File\n"), 0o600))
	require.NoError(t, os.WriteFile(path, []byte(base+choices), 0o600))

	// Act by publishing and selecting by name from the reviewed revision.
	_, err = lifecycle.Reload(t.Context())
	require.NoError(t, err)
	options := service.LaunchOptions()
	selected, initial, err := service.ManagedLaunch("review", options.Revision, "audit")

	// Assert backend identity, configured settings and top-level policy, not role policy.
	require.NoError(t, err)
	require.Equal(t, []string{"coding", "review"}, options.Names)
	require.Equal(t, []string{"audit"}, options.Workflows)
	require.Equal(t, "audit", initial.MustGet().ID)
	require.Equal(t, "unavailable-cli", selected.Backend.Bin)
	require.Equal(t, "small", selected.Choice.Model)
	require.Equal(t, "high", selected.Choice.Thinking)
	require.Equal(t, mo.Some(240), selected.Choice.MaxWaitSeconds)
	require.Equal(t, mo.Some(300), service.Config().Agents["review"].MaxWaitSeconds)
	require.Equal(t, "Shared\n\nExtra\n\nFile", selected.Choice.Instructions)
	require.Equal(t, cfg.IdleTTLSeconds, selected.IdleTTLSeconds)
	require.Equal(t, cfg.MaxDepth, service.Config().MaxDepth)
	require.Len(t, service.Config().Agents, 1)
	require.Equal(t, "Shared", service.Config().OrchestratorInstructions)

	// Act as the managed root using the current delegation policy.
	root := delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Agent:               config.Orchestrator,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.Some("root"),
		Depth:               0,
		Origin:              delegation.Origin{},
	}
	child, _, err := service.SelectLaunch(root, "review")

	// Assert the root may delegate at depth zero but cannot use the role's workflow grant.
	require.NoError(t, err)
	require.Equal(t, uint64(1), child.Depth)
	_, _, err = service.ManagedLaunch("review", options.Revision, "worker")
	require.ErrorIs(t, err, model.ErrWorkflowForbidden)

	// Act and assert free-form selection works only on the current publication.
	other, noWorkflow, err := service.ManagedLaunch("coding", options.Revision, "")
	require.NoError(t, err)
	require.True(t, noWorkflow.IsNone())
	require.Equal(t, "Shared", other.Choice.Instructions)
	_, _, err = service.ManagedLaunch("review", empty.Revision, "")
	require.Error(t, err)

	// Act by reloading a broken reference.
	const broken = "orchestrator: {managed: {review: {backend: missing}}}"
	require.NoError(t, os.WriteFile(path, []byte(base+broken), 0o600))
	_, err = lifecycle.Reload(t.Context())

	// Assert even the reviewed revision remains valid.
	require.ErrorContains(t, err, "missing")
	retained, retainedInitial, err := service.ManagedLaunch("review", options.Revision, "audit")
	require.NoError(t, err)
	require.Equal(t, selected, retained)
	require.Equal(t, initial, retainedInitial)

	// Arrange invalid root settings and an unsupported managed driver.
	for _, bad := range []struct{ yaml, key string }{
		{base + "workflow_dir: flows", "workflow_dir"},
		{"backends: {shell: {type: tmux, profile: antigravity}}\n" +
			"orchestrator: {managed: {review: {backend: shell}}}", "managed.review.backend"},
	} {
		require.NoError(t, os.WriteFile(path, []byte(bad.yaml), 0o600))
		// Act on the candidate without restarting the daemon.
		_, err = lifecycle.Reload(t.Context())
		// Assert the old revision remains available.
		require.ErrorContains(t, err, bad.key)
		require.Equal(t, options, service.LaunchOptions())
	}

	// Arrange each invalid scalar in either launch section without changing the other.
	for _, field := range []struct{ section, valid string }{
		{"agents.review", "300"},
		{"managed.review", "240"},
	} {
		for _, invalid := range []string{"0", "-10", "1.5", `"300"`, "null", "9223372037"} {
			candidate := strings.Replace(
				base+choices,
				"max_wait_seconds: "+field.valid,
				"max_wait_seconds: "+invalid,
				1,
			)
			require.NoError(t, os.WriteFile(path, []byte(candidate), 0o600))

			// Act through the startup loader and then through reload.
			_, startupErr := load()
			_, reloadErr := lifecycle.Reload(t.Context())

			// Assert neither path accepts the candidate and the published revision and limits are intact.
			for _, err := range []error{startupErr, reloadErr} {
				require.ErrorContains(t, err, field.section)
				require.ErrorContains(t, err, "max_wait_seconds")
			}
			require.Equal(t, options.Revision, service.LaunchOptions().Revision)
			require.Equal(t, mo.Some(300), service.Config().Agents["review"].MaxWaitSeconds)
			require.Equal(t, mo.Some(240), service.Config().ManagedOrchestrators["review"].MaxWaitSeconds)
		}
	}
}

// TestManagedCatalogExample verifies the shipped example against production decoders.
func TestManagedCatalogExample(t *testing.T) {
	t.Parallel()

	// Arrange the documented full configuration.
	path := filepath.Join("..", "..", "docs", "examples", "config.full.yaml")

	// Act through the startup loader and catalog.
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	options := catalog.New(cfg, nil).LaunchOptions()

	// Assert the picker lists configured names, not distinct backends or protocols.
	require.Equal(t, []string{"alternate", "coding", "daily", "design", "review"}, options.Names)
	require.Equal(t, 30, cfg.AutoArchiveAfterDays)
}

// TestManagedOrchestratorToolsValidation verifies driver and profile rules for orchestrator.managed tools filters.
func TestManagedOrchestratorToolsValidation(t *testing.T) {
	t.Parallel()

	// Arrange valid Antigravity ACP and Pi managed tool filters (including explicit empty allowlists).
	const validYAML = `backends:
  agy: {type: acp, profile: antigravity}
  pi: {type: pi}
  codex: {type: codex}
  gen: {type: acp, bin: /bin/true}
orchestrator:
  managed:
    agy_allow: {backend: agy, tools: [read_file, edit_file]}
    agy_exclude: {backend: agy, exclude_tools: [schedule]}
    agy_empty: {backend: agy, tools: []}
    pi_filtered: {backend: pi, tools: [read, bash], exclude_tools: [edit]}
    codex_plain: {backend: codex}
    gen_plain: {backend: gen}
`
	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.yaml")
	require.NoError(t, os.WriteFile(validPath, []byte(validYAML), 0o600))

	// Act by loading the valid configuration through production decoders.
	cfg, err := LoadConfig(validPath)

	// Assert allowed backends preserve None vs Some(empty) vs populated tool lists.
	require.NoError(t, err)
	require.Equal(t, mo.Some([]string{"read_file", "edit_file"}), cfg.ManagedOrchestrators["agy_allow"].Tools)
	require.True(t, cfg.ManagedOrchestrators["agy_allow"].ExcludeTools.IsNone())
	require.Equal(t, mo.Some([]string{"schedule"}), cfg.ManagedOrchestrators["agy_exclude"].ExcludeTools)
	require.Equal(t, mo.Some([]string{}), cfg.ManagedOrchestrators["agy_empty"].Tools)
	require.Equal(t, mo.Some([]string{"read", "bash"}), cfg.ManagedOrchestrators["pi_filtered"].Tools)
	require.Equal(t, mo.Some([]string{"edit"}), cfg.ManagedOrchestrators["pi_filtered"].ExcludeTools)

	// Arrange invalid configurations across Codex, ACP generic, and Antigravity extra_args --agent conflict.
	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "codex rejects tools",
			yaml: "backends: {c: {type: codex}}\n" +
				"orchestrator: {managed: {m: {backend: c, tools: [read]}}}",
			wantErr: "unsupported by Codex",
		},
		{
			name: "codex rejects exclude_tools",
			yaml: "backends: {c: {type: codex}}\n" +
				"orchestrator: {managed: {m: {backend: c, exclude_tools: [bash]}}}",
			wantErr: "unsupported by Codex",
		},
		{
			name: "codex rejects explicit empty tools",
			yaml: "backends: {c: {type: codex}}\n" +
				"orchestrator: {managed: {m: {backend: c, tools: []}}}",
			wantErr: "unsupported by Codex",
		},
		{
			name: "generic ACP rejects tools",
			yaml: "backends: {g: {type: acp, bin: /bin/true}}\n" +
				"orchestrator: {managed: {m: {backend: g, tools: [read_file]}}}",
			wantErr: "generic ACP profile does not support tools or exclude_tools",
		},
		{
			name: "generic ACP rejects explicit empty tools",
			yaml: "backends: {g: {type: acp, bin: /bin/true}}\n" +
				"orchestrator: {managed: {m: {backend: g, tools: []}}}",
			wantErr: "generic ACP profile does not support tools or exclude_tools",
		},
		{
			name: "generic ACP rejects exclude_tools",
			yaml: "backends: {g: {type: acp, profile: generic, bin: /bin/true}}\n" +
				"orchestrator: {managed: {m: {backend: g, exclude_tools: [bash]}}}",
			wantErr: "generic ACP profile does not support tools or exclude_tools",
		},
		{
			name: "antigravity ACP rejects extra_args --agent with tools",
			yaml: "backends: {a: {type: acp, profile: antigravity, extra_args: [\"--agent\", \"custom\"]}}\n" +
				"orchestrator: {managed: {m: {backend: a, tools: [read_file]}}}",
			wantErr: "extra_args --agent",
		},
		{
			name: "antigravity ACP rejects extra_args --agent with exclude_tools",
			yaml: "backends: {a: {type: acp, profile: antigravity, extra_args: [\"--agent=custom\"]}}\n" +
				"orchestrator: {managed: {m: {backend: a, exclude_tools: [schedule]}}}",
			wantErr: "extra_args --agent",
		},
		{
			name: "pi rejects blank tools entry",
			yaml: "backends: {p: {type: pi}}\n" +
				"orchestrator: {managed: {m: {backend: p, tools: [\" \"]}}}",
			wantErr: "tools[0]",
		},
		{
			name: "pi rejects blank exclude_tools entry",
			yaml: "backends: {p: {type: pi}}\n" +
				"orchestrator: {managed: {m: {backend: p, exclude_tools: [\"\"]}}}",
			wantErr: "exclude_tools[0]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			badPath := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".yaml")
			require.NoError(t, os.WriteFile(badPath, []byte(tc.yaml), 0o600))

			// Act by validating through the production config loader.
			_, loadErr := LoadConfig(badPath)

			// Assert rejection identifies the managed profile and driver/profile constraint.
			require.ErrorContains(t, loadErr, "managed.m")
			require.ErrorContains(t, loadErr, tc.wantErr)
		})
	}
}

// TestLoadCatalogSettings checks that driver options and workflow selections survive startup loading.
func TestLoadCatalogSettings(t *testing.T) {
	t.Parallel()

	// Arrange named installations and roles with settings owned by each driver.
	const yaml = `server: {tmux_socket: catalog-fixture}
workflows_dir: flows
backends:
  pi-review: {type: pi, session_dir: sessions/review}
  pi-build: {type: pi, session_dir: sessions/build}
  codex-review: {type: codex}
  acp-review: {type: acp, bin: fixture-acp}
  acp-explicit: {type: acp, profile: generic, bin: fixture-acp}
  terminal: {type: tmux, profile: antigravity, tmux_rows: 37, data_dir: terminal/data, agents_dir: terminal/agents}
orchestrator:
  agents: [review]
  managed:
    review: {backend: pi-build}
  clients:
    antigravity:
      description: Main orchestrator.
      tools: [read_file, edit_file]
    codex:
      sandbox_mode: workspace-write
      approval_policy: on-request
      web_search: cached
      shell_tool: false
    claude:
      description: Claude orchestrator.
      tools: [Read, Edit]
      disallowed_tools: [WebFetch]
      model: sonnet
      effort: high
      permission_mode: acceptEdits
    pi:
      tools: [read, grep, 'mcp__subfleet__*']
      exclude_tools: [bash]
      replace_system_prompt: true
agents:
  coder: {backend: codex-review, description: Implement}
  review: {backend: codex-review, description: Review, mode: read-only,
           workflows: '*', initial_workflow: audit}
  terminal-review: {backend: terminal, description: Terminal review, use_agent: fixture-reviewer}
  pi-role: {backend: pi-build, description: Pi, replace_system_prompt: true}
  acp-role: {backend: acp-review, description: ACP, mode: review}
`
	dir := t.TempDir()
	flows := filepath.Join(dir, "flows")
	require.NoError(t, os.Mkdir(flows, 0o700))
	const audit = "description: Audit\nstages: [{id: work, initial: true, final: true, goal: Review, prompt: Check}]"
	require.NoError(t, os.WriteFile(filepath.Join(flows, "audit.yml"), []byte(audit), 0o600))
	path := filepath.Join(dir, "catalog.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))

	// Act through the startup loader without opening a listener or invoking a backend.
	cfg, err := LoadConfig(path)
	require.NoError(t, err)

	// Assert decoded field values, including paths resolved relative to the YAML file.
	require.Equal(t, "audit", cfg.Agents["review"].InitialWorkflow.MustGet())
	require.True(t, cfg.Agents["terminal-review"].InitialWorkflow.IsNone())
	var server struct {
		Socket string `json:"tmux_socket"`
	}
	require.NoError(t, json.Unmarshal(cfg.ServerDriverSettings[driver.TmuxSession], &server))
	require.Equal(t, "catalog-fixture", server.Socket)
	for name, sessionDir := range map[string]string{"pi-review": "review", "pi-build": "build"} {
		var pi struct {
			SessionDir string `json:"session_dir"`
		}
		require.NoError(t, json.Unmarshal(cfg.Backends[name].Settings, &pi), name)
		require.Equal(t, filepath.Join(dir, "sessions", sessionDir), pi.SessionDir, name)
	}
	var codex struct {
		Mode string `json:"mode"`
	}
	require.NoError(t, json.Unmarshal(cfg.Agents["review"].Settings, &codex))
	require.Equal(t, "read-only", codex.Mode)
	require.JSONEq(t, `{"mode":"danger-full-access"}`, string(cfg.Agents["coder"].Settings))
	require.Equal(t, driver.PiRPC, cfg.Backends["pi-build"].Driver)
	require.Empty(t, cfg.Backends["pi-build"].Profile)
	require.JSONEq(
		t,
		`{"session_dir":"","use_agent":"","replace_system_prompt":true}`,
		string(cfg.Agents["pi-role"].Settings),
	)
	require.Equal(t, driver.CodexAppServer, cfg.Backends["codex-review"].Driver)
	require.Empty(t, cfg.Backends["codex-review"].Profile)
	require.Equal(t, driver.TmuxSession, cfg.Backends["terminal"].Driver)
	require.Equal(t, driver.Antigravity, cfg.Backends["terminal"].Profile)
	require.Equal(t, driver.ACP, cfg.Backends["acp-review"].Driver)
	require.Equal(t, driver.Generic, cfg.Backends["acp-review"].Profile)
	require.Equal(t, cfg.Backends["acp-review"], cfg.Backends["acp-explicit"])
	require.JSONEq(t, `{"mode":"review"}`, string(cfg.Agents["acp-role"].Settings))
	var terminal struct {
		Rows            int    `json:"tmux_rows"`
		ProfileSettings []byte `json:"profile_settings"`
	}
	require.NoError(t, json.Unmarshal(cfg.Backends["terminal"].Settings, &terminal))
	require.Equal(t, 37, terminal.Rows)
	var terminalProfile struct {
		DataDir string `json:"data_dir"`
	}
	require.NoError(t, json.Unmarshal(terminal.ProfileSettings, &terminalProfile))
	require.Equal(t, filepath.Join(dir, "terminal", "data"), terminalProfile.DataDir)
	var terminalRole struct {
		UseAgent string `json:"use_agent"`
	}
	require.NoError(t, json.Unmarshal(cfg.Agents["terminal-review"].Settings, &terminalRole))
	require.Equal(t, "fixture-reviewer", terminalRole.UseAgent)

	// Arrange a launch from the loaded generation before workflows are disabled.
	agents := catalog.New(cfg, nil)
	host := delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Agent:               "orchestrator",
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.None[string](),
		Depth:               0,
		Origin:              delegation.Origin{},
	}
	launch, initial, err := agents.SelectLaunch(host, "review")
	require.NoError(t, err)
	require.Equal(t, "codex-review", launch.Role.Backend)
	agents.Publish(config.Config{})

	// Act after publication with no run store available to reconstruct the launch.
	service := workflow.New(nil, nil, nil, agents, workflow.ActivationText{
		Activation: mcp.FormatActivation,
		FollowUp:   mcp.FormatFollowUp,
	})
	run := initial.MustGet().Start()
	first, err := service.Guidance(t.Context(), "sf-1", delegation.Origin{}, mo.Some(run))
	require.NoError(t, err)
	next, err := service.Guidance(t.Context(), "sf-1", delegation.Origin{}, mo.None[model.Run]())

	// Assert only the selected first task still carries the activation.
	require.NoError(t, err)
	require.Contains(t, first, run.ID)
	require.Contains(t, first, `"workflow_id":"audit"`)
	require.Empty(t, next)
}

// TestLoadClaudeClientNullAndEmptyBlocks verifies null and empty orchestrator.clients.claude blocks load with defaults.
func TestLoadClaudeClientNullAndEmptyBlocks(t *testing.T) {
	t.Parallel()

	// Arrange null and empty Claude orchestrator client YAML blocks.
	cases := []struct {
		name string
		yaml string
	}{
		{name: "null claude block", yaml: "orchestrator:\n  clients:\n    claude: null\n"},
		{name: "empty claude block", yaml: "orchestrator:\n  clients:\n    claude: {}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0o600))

			// Act: load through production LoadConfig with registered orchestrator client decoders.
			_, err := LoadConfig(path)

			// Assert loading succeeds without error.
			require.NoError(t, err)
		})
	}
}

// TestRejectWorkflowSelection checks startup against an existing definition and both supported file extensions.
func TestRejectWorkflowSelection(t *testing.T) {
	t.Parallel()
	// Arrange a role with no grant for the requested initial workflow.
	const settings = `workflows_dir: .
backends: {b: {type: pi}}
agents: {worker: {backend: b, description: Worker, initial_workflow: review}}
`
	const definition = "description: Review\nstages: [{id: work, initial: true, final: true, goal: Review, prompt: Check}]"
	dir := t.TempDir()
	path := filepath.Join(dir, "service.conf")
	require.NoError(t, os.WriteFile(path, []byte(settings), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "review.yml"), []byte(definition), 0o600))
	// Act and assert: a known workflow still needs a grant on the role.
	_, err := LoadConfig(path)
	require.ErrorContains(t, err, "initial_workflow")
	require.ErrorContains(t, err, "review")
	// Act with both extensions defining the same workflow ID and no role restrictions.
	require.NoError(t, os.WriteFile(path, []byte("workflows_dir: ."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "review.yaml"), []byte(definition), 0o600))
	_, err = LoadConfig(path)
	// Assert startup fails before publishing an ambiguous catalog.
	require.ErrorContains(t, err, "duplicate")
	require.ErrorContains(t, err, "review")
}

// TestRejectInvalidCatalogConfig checks field-specific diagnostics from the production loader.
func TestRejectInvalidCatalogConfig(t *testing.T) {
	t.Parallel()

	// Arrange invalid instance, grant, role, and driver-specific fields.
	cases := []struct{ name, config, want string }{
		{"blank managed name", "orchestrator: {managed: {' ': {backend: local}}}", "name"},
		{"duplicate managed name", "orchestrator: {managed: {a: {}, a: {}}}", "already defined"},
		{"missing managed backend", "orchestrator: {managed: {a: {}}}", "backend"},
		{"managed tools", "orchestrator: {managed: {a: {backend: local, tools: []}}}", "tools"},
		{"managed grant", "orchestrator: {managed: {a: {backend: local, agents: '*'}}}", "agents"},
		{"blank managed model", "orchestrator: {managed: {a: {backend: local, model: ' '}}}", "model"},
		{"invalid managed thinking", "orchestrator: {managed: {a: {backend: local, thinking: true}}}", "thinking"},
		{
			"missing managed file",
			"orchestrator: {managed: {a: {backend: local, instructions_file: bad}}}",
			"instructions_file",
		},
		{"unknown backend type", "backends: {pi: {type: unknown}}", "unsupported backend type"},
		{
			"legacy flat antigravity type",
			"backends: {example: {type: antigravity}}",
			`unsupported backend type "antigravity"`,
		},
		{"tmux missing profile", "backends: {example: {type: tmux}}", `backend type "tmux" requires profile`},
		{
			"tmux unknown profile",
			"backends: {example: {type: tmux, profile: unknown}}",
			`unknown terminal profile "unknown"`,
		},
		{
			"pi with profile",
			"backends: {example: {type: pi, profile: generic}}",
			`backend type "pi" does not support profile`,
		},
		{
			"codex with profile",
			"backends: {example: {type: codex, profile: antigravity}}",
			`backend type "codex" does not support profile`,
		},
		{"acp unknown profile", "backends: {example: {type: acp, profile: unknown}}", `unknown ACP profile "unknown"`},
		{"explicit empty binary", "backends: {example: {type: pi, bin: ''}}", "bin must not be blank"},
		{
			"process home override",
			"backends: {example: {type: pi, env: {HOME: /other}}}",
			`invalid backend environment setting "HOME"`,
		},
		{"nonstring environment", "backends: {example: {type: pi, env: {VALUE: 123}}}", "decode env:"},
		{"nonstring argument", "backends: {example: {type: pi, extra_args: [123]}}", "decode extra_args:"},
		{
			"Pi managed extension scalar",
			"backends: {example: {type: pi, managed_extensions: extension.ts}}",
			"managed_extensions",
		},
		{
			"Pi managed extension nonstring item",
			"backends: {example: {type: pi, managed_extensions: [true]}}",
			"managed_extensions",
		},
		{
			"Pi managed extension blank path",
			"backends: {example: {type: pi, managed_extensions: [' ']}}",
			"managed_extensions",
		},
		{
			"Pi override even with missing executable",
			"backends: {example: {type: pi, bin: ./offline, extra_args: [--mode=print]}}",
			`configured Pi extra_args cannot override driver-owned option "--mode"`,
		},
		{
			"Antigravity batch option without a role",
			"backends: {example: {type: tmux, profile: antigravity, bin: ./offline, extra_args: [--headless]}}",
			`extra_args cannot override the Antigravity terminal launch: "--headless"`,
		},
		{
			"Antigravity override of configured native agent",
			"backends: {example: {type: tmux, profile: antigravity, extra_args: [--agent=override]}}\n" +
				"agents: {reviewer: {backend: example, description: Review, use_agent: native}}",
			`extra_args cannot override the Antigravity role agent: "--agent=override"`,
		},
		{
			"Codex override of its transport",
			"backends: {example: {type: codex, bin: ./offline, extra_args: [--listen]}}",
			`cannot override driver-owned Codex option "--listen" with extra_args`,
		},
		{"wrong driver option", "backends: {example: {type: pi, codex_home: cli}}", `unsupported setting "codex_home"`},
		{
			"invalid terminal dimension",
			"backends: {example: {type: tmux, profile: antigravity, tmux_rows: 0}}",
			"tmux_cols and tmux_rows must be positive",
		},
		{
			"nonfinite terminal timeout",
			"backends: {example: {type: tmux, profile: antigravity, acknowledgment_timeout_seconds: .inf}}",
			"acknowledgment_timeout_seconds must be finite and positive",
		},
		{
			"invalid server socket with no backends",
			"server: {tmux_socket: ''}",
			"tmux_socket must be a nonempty socket name",
		},
		{
			"unconfigured backend",
			"agents: {reviewer: {backend: missing, description: Review}}",
			`refers to unknown backend "missing"`,
		},
		{
			"invalid allowed role",
			"orchestrator: {agents: [not-configured]}",
			`agents refers to unknown agent "not-configured"`,
		},
		{"missing catalog", "workflows_dir: missing-directory", "missing-directory"},
		{
			"invalid role grant",
			"backends: {p: {type: pi}}\nagents: {a: {backend: p, description: Test, workflows: [missing]}}",
			"missing",
		},
		{
			"reserved role with valid launch settings",
			"backends: {pi: {type: pi}}\nagents: {orchestrator: {backend: pi, description: Test}}",
			"orchestrator",
		},
		{"invalid allowlist", "orchestrator: {agents: reviewer}", "decode agents:"},
		{
			"invalid role mode",
			"backends: {named: {type: codex}}\n" +
				"agents: {reviewer: {backend: named, description: Review, mode: invalid}}",
			`unsupported Codex mode "invalid"`,
		},
		{
			"missing instructions file",
			"backends: {named: {type: pi}}\n" +
				"agents: {reviewer: {backend: named, description: Review, instructions_file: missing.md}}",
			`missing.md": stat`,
		},
		{
			"invalid role TTL",
			"backends: {named: {type: pi}}\n" +
				"agents: {reviewer: {backend: named, description: Review, idle_ttl_seconds: 0}}",
			"idle_ttl_seconds must be positive",
		},
		{
			"unknown orchestrator client",
			"orchestrator: {clients: {unknown: {}}}",
			`unknown orchestrator client "unknown"`,
		},
		{
			"legacy top-level orchestrator tools",
			"orchestrator: {tools: [read_file]}",
			"tools",
		},
		{
			"unknown antigravity orchestrator client setting",
			"orchestrator: {clients: {antigravity: {bad_key: true}}}",
			"bad_key",
		},
		{
			"unknown codex orchestrator client setting",
			"orchestrator: {clients: {codex: {bad_key: true}}}",
			"bad_key",
		},
		{
			"invalid codex orchestrator sandbox_mode",
			"orchestrator: {clients: {codex: {sandbox_mode: full-auto}}}",
			"sandbox_mode",
		},
		{
			"invalid codex orchestrator approval_policy",
			"orchestrator: {clients: {codex: {approval_policy: always}}}",
			"approval_policy",
		},
		{
			"invalid codex orchestrator web_search",
			"orchestrator: {clients: {codex: {web_search: online}}}",
			"web_search",
		},
		{
			"unknown claude orchestrator client setting",
			"orchestrator: {clients: {claude: {bad_key: true}}}",
			"bad_key",
		},
		{
			"invalid claude orchestrator effort",
			"orchestrator: {clients: {claude: {effort: extreme}}}",
			"effort",
		},
		{
			"invalid claude orchestrator permission_mode",
			"orchestrator: {clients: {claude: {permission_mode: unrestricted}}}",
			"permission_mode",
		},
		{
			"unknown pi orchestrator client setting",
			"orchestrator: {clients: {pi: {bad_key: true}}}",
			"bad_key",
		},
		{
			"blank pi orchestrator tool entry",
			"orchestrator: {clients: {pi: {tools: [' ']}}}",
			"tools",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.config), 0o600))

			// Act by loading through the same decoders as the CLI.
			_, err := LoadConfig(path)

			// Assert the validation cause, not a fragment of the temporary path.
			require.ErrorContains(t, err, tc.want)
		})
	}
}
