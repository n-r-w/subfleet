//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/app"
	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestManagedBridge checks bound workflow origins and handle isolation across reload and a cold reopen.
//
//nolint:tparallel // The first daemon and its bridge processes must exit before reopening the same database.
func TestManagedBridge(t *testing.T) {
	t.Parallel()
	// Arrange an actual stdio client and daemon services. Only the native assistant is a fixture.
	ctx, cancel := context.WithTimeout(t.Context(), managedScenarioTimeout)
	t.Cleanup(cancel)
	dir := t.TempDir()
	cfg := managedConfig(t, dir)
	var owner, runID, oldProof string
	t.Run("launch", func(t *testing.T) {
		rt := newManagedRuntime(t, ctx, cfg)
		owner = reserveManaged(t, rt.db, dir)
		binding, material := openManaged(t, rt, owner)
		oldProof = material.Proof
		// Assert only the one-way verifier is stored and it cannot act as an ordinary bearer.
		var verifier string
		require.NoError(
			t,
			rt.db.Reader.QueryRowContext(ctx, `SELECT token_hash FROM orchestrators WHERE id=?`, owner).Scan(&verifier),
		)
		require.Equal(t, material.Verifier, verifier)
		require.NotEqual(t, material.Proof, verifier)
		for _, token := range []string{"managed", material.Proof, material.Verifier} {
			_, err := rt.auth.VerifyOrchestrator(ctx, delegation.Credentials{
				SessionID: mo.None[string](),
				Token:     token,
			})
			require.Error(t, err)
		}
		client, changed := managedClient(t, ctx, rt.url, material.Proof)
		// Assert a handshake alone cannot satisfy readiness.
		select {
		case <-material.Ready:
			t.Fatal("ready before discovery")
		default:
		}
		// Act through a bridge installed with --managed-by-hooks, including repeated discovery.
		require.Contains(t, inventory(t, ctx, client), "init")
		select {
		case <-material.Ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		for range 2 {
			init := managedCall(t, ctx, client, "init", map[string]any{"cwd": t.TempDir()})
			// Assert restoration did not allocate another owner.
			require.Equal(t, "managed", init["orchestrator_token"])
			require.Len(t, init["subagents"], 1)
			require.Len(t, init["workflows"], 1)
		}
		// Arrange a registered directory where fresh Git discovery fails.
		gitFile := filepath.Join(dir, ".git")
		require.NoError(t, os.WriteFile(gitFile, []byte("gitdir: missing\n"), 0o600))
		_, gitErr := projectdir.New(hostfile.New()).ResolveGitCommonDir(ctx, dir)
		require.Error(t, gitErr)
		assertOrigin := func(id string) {
			t.Helper()
			var cwd, physical string
			var git sql.NullString
			const query = `SELECT cwd,physical_cwd,git_common_dir FROM workflow_runs WHERE id=? AND orchestrator_id=?`
			require.NoError(t, rt.db.Reader.QueryRowContext(ctx, query, id, owner).Scan(&cwd, &physical, &git))
			require.Equal(t, dir, cwd)
			require.Equal(t, dir, physical)
			require.False(t, git.Valid)
		}
		// Act with a conflicting but valid directory.
		first := managedCall(
			t,
			ctx,
			client,
			"workflow_activate",
			map[string]any{"workflow_id": "review", "cwd": t.TempDir()},
		)
		// Assert the run retained the bound origin rather than the supplied directory.
		assertOrigin(first["run_id"].(string))
		// Act by closing the first run and activating again without a directory.
		managedCall(
			t,
			ctx,
			client,
			"workflow_exit",
			map[string]any{"run_id": first["run_id"], "revision": 1, "reason": "done"},
		)
		run := managedCall(t, ctx, client, "workflow_activate", map[string]any{"workflow_id": "review"})
		runID = run["run_id"].(string)
		// Assert the same origin works without Git metadata or a caller-supplied cwd.
		assertOrigin(runID)
		require.NoError(t, os.Remove(gitFile))
		// Act by starting a live child under the same registration.
		task := map[string]any{"subagent": "worker", "cwd": dir, "description": "owned", "prompt": "hold"}
		child := managedCall(t, ctx, client, "subagent_start", task)
		require.Equal(t, "sf-1", child["session_id"])
		// Act as the nested caller. The parent's marker never selects an owner here.
		_, nestedErr := rt.auth.VerifyOrchestrator(ctx, delegation.Credentials{
			SessionID: mo.Some("sf-1"),
			Token:     "managed",
		})
		require.Error(t, nestedErr)
		// Arrange an independent owner and try to select it with model input.
		other := reserveManaged(t, rt.db, dir)
		require.Equal(t, "orch-2", other)
		_, second := openManaged(t, rt, other)
		stranger, _ := managedClient(t, ctx, rt.url, second.Proof)
		deniedCall(
			t,
			ctx,
			stranger,
			"workflow_inspect",
			map[string]any{"orchestrator_token": "managed", "run_id": runID},
		)
		deniedCall(
			t,
			ctx,
			stranger,
			"subagent_status",
			map[string]any{"orchestrator_token": "managed", "session_id": "sf-1"},
		)
		deniedCall(t, ctx, client, "subagent_status", map[string]any{"orchestrator_token": other})
		deniedCall(t, ctx, client, "workflow_inspect", map[string]any{"run_id": runID})
		// Act by removing the last grants with the child still running.
		_, err := rt.lifecycle.Reload(ctx)
		require.NoError(t, err)
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// Assert stale launch tools have no authority, and another owner has no continuations.
		deniedCall(t, ctx, client, "subagent_start", task)
		deniedCall(
			t,
			ctx,
			client,
			"workflow_activate",
			map[string]any{"orchestrator_token": "managed", "workflow_id": "review", "run_id": runID, "revision": 1},
		)
		require.Equal(t, []string{"init"}, inventory(t, ctx, stranger))
		select {
		case <-second.Ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		assertContinuation(t, ctx, client, runID)
		// Act by stopping the child only, then waiting through the still-bound root.
		managedCall(t, ctx, client, "subagent_stop", map[string]any{"session_id": "sf-1"})
		waited := managedCall(t, ctx, client, "subagent_wait", map[string]any{"session_ids": []string{"sf-1"}})
		// Assert the parent stop consumed the outcome without invalidating the root binding.
		require.Empty(t, waited["results"])
		require.Equal(t, []any{"sf-1"}, waited["inactive_session_ids"])
		require.Equal(t, int64(1), binding.Epoch)
	})
	if t.Failed() {
		return
	}
	// Arrange a daemon restart with no grants and a stale proof in the old process.
	cfg.Orchestrator = config.Permissions{}
	cfg.Workflows = nil
	rt := newManagedRuntime(t, ctx, cfg)
	// Assert startup retired the durable binding, not just its in-memory readiness.
	var active int
	require.NoError(
		t,
		rt.db.Reader.QueryRowContext(ctx, `SELECT count(token_hash) FROM orchestrators WHERE managed_epoch IS NOT NULL`).
			Scan(&active),
	)
	require.Zero(t, active)
	// Act and assert the old proof is unusable, and a delayed cleanup cannot revoke a replacement.
	_, err := rt.auth.VerifyBinding(ctx, oldProof)
	require.Error(t, err)
	old, previous := openManaged(t, rt, owner)
	current, material := openManaged(t, rt, owner)
	require.NotEqual(t, oldProof, material.Proof)
	require.Greater(t, current.Epoch, old.Epoch)
	require.NoError(t, rt.db.Transact(ctx, func(tx *sql.Tx) error { return registration.RevokeManaged(ctx, tx, old) }))
	_, err = rt.auth.VerifyBinding(ctx, previous.Proof)
	require.Error(t, err)
	client, _ := managedClient(t, ctx, rt.url, material.Proof)
	assertContinuation(t, ctx, client, runID)
	// Act by continuing the original child from its saved native conversation.
	managedCall(t, ctx, client, "subagent_send", map[string]any{"session_id": "sf-1", "message": "continue"})
	results := managedCall(t, ctx, client, "subagent_wait", map[string]any{"session_ids": []string{"sf-1"}})
	// Assert the result belongs to this follow-up, not to the pre-restart stop.
	require.Equal(
		t,
		[]any{map[string]any{"session_id": "sf-1", "outcome": "completed", "response": "continued"}},
		results["results"],
	)
	// Act on the saved graph, independent of the now disabled catalog.
	moved := managedCall(
		t,
		ctx,
		client,
		"workflow_transition",
		map[string]any{"run_id": runID, "revision": 1, "to": "done", "basis": "finished"},
	)
	require.EqualValues(t, 2, moved["revision"])
	closed := managedCall(
		t,
		ctx,
		client,
		"workflow_exit",
		map[string]any{"run_id": runID, "revision": 2, "reason": "done"},
	)
	require.Equal(t, "exited", closed["status"])
	// Act by retiring a connected handle. Even repeated SDK requests must reauthenticate.
	require.NoError(
		t,
		rt.db.Transact(ctx, func(tx *sql.Tx) error { return registration.RevokeManaged(ctx, tx, current) }),
	)
	_, err = client.ListTools(ctx, nil)
	require.Error(t, err)
}

func assertContinuation(t *testing.T, ctx context.Context, client *mcp.ClientSession, runID string) {
	t.Helper()
	require.ElementsMatch(
		t,
		[]string{
			"init",
			"subagent_status",
			"subagent_wait",
			"subagent_send",
			"subagent_stop",
			"workflow_find",
			"workflow_inspect",
			"workflow_transition",
			"workflow_exit",
		},
		inventory(t, ctx, client),
	)
	init := managedCall(t, ctx, client, "init", map[string]any{})
	require.Empty(t, init["subagents"])
	require.Empty(t, init["workflows"])
	require.Len(t, managedCall(t, ctx, client, "subagent_status", map[string]any{})["sessions"], 1)
	require.Len(t, managedCall(t, ctx, client, "workflow_find", map[string]any{})["runs"], 1)
	require.Equal(t, runID, managedCall(t, ctx, client, "workflow_inspect", map[string]any{"run_id": runID})["run_id"])
}

func managedFixtures(t *testing.T, dir string) (flows, bin string) {
	t.Helper()
	flows = t.TempDir()
	const definition = `description: Review
stages:
 - {id: work, initial: true, goal: Review, prompt: Check}
 - {id: done, final: true, goal: Finish, prompt: Report}
transitions: [{from: work, to: done, type: advance}]`
	require.NoError(t, os.WriteFile(filepath.Join(flows, "review.yaml"), []byte(definition), 0o600))
	bin = filepath.Join(dir, "pi")
	const script = `#!/bin/sh
[ -z "${SUBFLEET_MANAGED_PROOF+x}" ] || exit 42
if [ "$1" = --version ]; then echo 1.7.0; exit; fi
[ "$SUBFLEET_SESSION_ID" = sf-1 ] || exit 43
while [ "$#" -gt 1 ]; do
 if [ "$1" = --session-id ]; then native=$2; break; fi
 shift
done
if [ ! -e history ]; then
 printf '{"type":"session","id":"%s","cwd":"%s","timestamp":"2025-01-01T00:00:00Z"}\n' "$native" "$PWD" >history
fi
while IFS= read -r line; do
 id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
 case "$line" in
  *'"type":"get_state"'*)
   printf '{"type":"response","id":"%s","command":"get_state","success":true,' "$id"
   printf '"data":{"sessionId":"%s","sessionFile":"%s/history","messageCount":1}}\n' "$native" "$PWD";;
  *'"type":"prompt"'*)
   printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
   case "$line" in *continue*)
    printf '{"type":"message_end","message":{"role":"assistant","stopReason":"stop",'
    echo '"content":[{"type":"text","text":"continued"}]}}'
    echo '{"type":"agent_settled"}';;
   esac;;
  *'"type":"abort"'*) printf '{"type":"response","id":"%s","command":"abort","success":true}\n' "$id"
   echo '{"type":"agent_settled","aborted":true}';;
 esac
done`
	require.NoError(t, os.WriteFile(bin, []byte(script), 0o700))
	return flows, bin
}

// managedConfig prepares a fresh fixture, including its initial SQLite seed; it is not a reload helper.
func managedConfig(t *testing.T, dir string) config.Config {
	t.Helper()
	flows, bin := managedFixtures(t, dir)
	path := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf(`workflows_dir: %q
server: {state_dir: %q, port: 0}
backends:
  fixture: {type: pi, bin: %q, env: {SUBFLEET_MANAGED_PROOF: conflict}}
agents:
  worker: {backend: fixture, description: Worker}
`, flows, dir, bin)
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	cfg, err := app.LoadConfig(path)
	require.NoError(t, err)
	// Assert launch-only material cannot become part of a saved backend snapshot.
	require.NotContains(t, cfg.Backends["fixture"].Env, "SUBFLEET_MANAGED_PROOF")
	stateSeed.Copy(t, cfg.StateDir)
	return cfg
}

type managedRuntime struct {
	db        *sqlite.Service
	auth      *orchestrator.Service
	lifecycle *daemon.Service
	url       string
}

func newManagedRuntime(t *testing.T, ctx context.Context, cfg config.Config) *managedRuntime {
	t.Helper()
	db, err := sqlite.New(ctx, cfg.StateDir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	registrations := registration.New(db)
	require.NoError(t, registrations.ResetManaged(ctx))
	dirs, observations := projectdir.New(hostfile.New()), live.New()
	auth := orchestrator.New(registrations, dirs, observations, time.Now)
	peer := pi.New()
	roles := catalog.New(cfg, map[driver.Kind]catalog.AvailabilityChecker{driver.PiRPC: peer})
	queries, runs := inspection.New(db.Reader), runstore.New(db)
	workflows := workflow.New(runs, observations, dirs, roles, workflow.ActivationText{
		Activation: mcpcontroller.FormatActivation,
		FollowUp:   mcpcontroller.FormatFollowUp,
	})
	store := executionrepo.New(db, runs)
	executor := execution.New(
		store,
		queries,
		dirs,
		roles,
		workflows,
		observations,
		map[driver.Kind]execution.Driver{driver.PiRPC: peer},
	)
	statuses := status.New(queries, store, observations, executor.Shutdown(), time.Now)
	usecase := mcpuc.New(roles, auth, statuses, executor, workflows, store, observations, nil)
	controller := mcpcontroller.New(usecase, "test")
	load := func() (config.Config, error) {
		candidate := cfg
		candidate.Orchestrator = config.Permissions{}
		candidate.Workflows = nil
		return candidate, nil
	}
	lifecycle, err := daemon.New(
		ctx,
		cfg,
		load,
		roles,
		executor,
		nil,
		new(slog.LevelVar),
		controller.RefreshTools,
		nil,
		observations,
		nil,
		nil,
	)
	require.NoError(t, err)
	require.NoError(t, executor.Restore(ctx))
	server := httptest.NewServer(controller)
	t.Cleanup(func() {
		controller.BeginShutdown()
		require.NoError(t, controller.CloseSessions())
		server.Close()
		lifecycle.BeginShutdown()
		require.NoError(t, lifecycle.Close(ctx))
	})
	return &managedRuntime{
		db:        db,
		auth:      auth,
		lifecycle: lifecycle,
		url:       server.URL,
	}
}

func reserveManaged(t *testing.T, db *sqlite.Service, dir string) string {
	t.Helper()
	var owner string
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		var err error
		owner, err = registration.CreateManaged(t.Context(), tx, dir, dir, mo.None[string](), time.Now())
		return err
	}))
	return owner
}

func openManaged(t *testing.T, rt *managedRuntime, owner string) (delegation.ManagedBinding, execution.ManagedProof) {
	t.Helper()
	material := rt.auth.IssueBinding()
	t.Cleanup(material.Retire)
	var binding delegation.ManagedBinding
	require.NoError(t, rt.db.Transact(t.Context(), func(tx *sql.Tx) error {
		var err error
		binding, err = registration.BindManaged(t.Context(), tx, owner, material.Verifier)
		return err
	}))
	return binding, material
}

// managedClient connects a bound CLI bridge and exposes tool inventory change notifications.
func managedClient(t *testing.T, ctx context.Context, url, proof string) (*mcp.ClientSession, <-chan struct{}) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(
		ctx,
		exe,
		"-test.run=^TestCLIErrorOutput$",
		"--",
		"mcp",
		"--url",
		url,
		"--managed-by-hooks",
	)
	cmd.Stderr = os.Stderr
	cmd.Env = proc.LaunchEnvironment(
		append(cmd.Environ(), "SUBFLEET_SESSION_ID=sf-99", raceChildEnv()),
		map[string]string{"SUBFLEET_SESSION_ID": "sf-10", "SUBFLEET_MANAGED_PROOF": "configured"},
		proc.ManagedEnv(proof),
	)
	changed := make(chan struct{}, 1)
	//nolint:exhaustruct_v5 // The SDK defaults the remaining client settings.
	client := mcp.NewClient(
		&mcp.Implementation{Name: "fixture", Version: "1"},
		&mcp.ClientOptions{
			ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
		},
	)
	session, err := client.Connect(
		ctx,
		&mcp.CommandTransport{Command: cmd, TerminateDuration: 0, MaxLineLength: 0},
		&mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session, changed
}

func inventory(t *testing.T, ctx context.Context, client *mcp.ClientSession) []string {
	t.Helper()
	list, err := client.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func managedCall(
	t *testing.T,
	ctx context.Context,
	client *mcp.ClientSession,
	name string,
	args map[string]any,
) map[string]any {
	t.Helper()
	if name != "init" {
		args["orchestrator_token"] = "managed"
	}
	//nolint:exhaustruct_v5 // The SDK defaults optional request metadata.
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.False(t, result.IsError, "%s: %v", name, result.Content)
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &data))
	return data
}

func deniedCall(t *testing.T, ctx context.Context, client *mcp.ClientSession, name string, args map[string]any) {
	t.Helper()
	//nolint:exhaustruct_v5 // The SDK defaults optional request metadata.
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.True(t, result.IsError, name)
}
