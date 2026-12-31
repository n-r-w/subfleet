//go:build integration

package tmux

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

//go:generate go tool mockgen -destination=driver_mock_test.go -package=tmux -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/execution Driver

// TestStopDuringPaneCreation holds the real new-session receipt until Stop has canceled the cold launch.
func TestStopDuringPaneCreation(t *testing.T) {
	t.Parallel()
	// Arrange a private server, a recording PTY peer, and a client that can delay only its creation receipt.
	f := newFakeTmuxFixture(t)
	control := receiptServer(t, f)
	ctrl := gomock.NewController(t)
	driverService := receiptDriver(t, ctrl, f.dir)
	// Forward every operation unchanged, exposing the actual launch lifetime to order the receipt after cancellation.
	adapter := NewMockDriver(ctrl)
	adapter.EXPECT().PrepareLaunch(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(driverService.PrepareLaunch)
	adapter.EXPECT().PrepareResume(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(driverService.PrepareResume).AnyTimes()
	adapter.EXPECT().ValidateSaved(gomock.Any()).DoAndReturn(driverService.ValidateSaved).AnyTimes()
	launches := make(chan context.Context, 3)
	adapter.EXPECT().Launch(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, prepared executionuc.PreparedLaunch, req executionuc.LaunchRequest,
			events chan<- executionuc.DriverEvent,
		) (executionuc.AgentHandle, error) {
			launches <- ctx
			return driverService.Launch(ctx, prepared, req, events)
		},
	).AnyTimes()
	sessions, queries, statuses := receiptExecution(t, f.launchSettings(nil), adapter)
	const owner = "orch-1"
	actor := delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Agent:               config.Orchestrator,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.Some(owner),
		Depth:               0,
		Origin:              delegation.Origin{},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	id, err := sessions.Start(ctx, mcp.SessionCall{
		Owner: owner,
		ID:    mo.None[string](),
	}, actor, mcp.StartRequest{
		Agent:       "worker",
		CWD:         f.dir,
		Description: "receipt",
		Prompt:      "original",
	})
	require.NoError(t, err)
	<-launches
	outcome, err := sessions.Stop(ctx, owner, id)
	require.NoError(t, err)
	require.Equal(t, execution.Completed, outcome)
	delivered, err := statuses.Wait(ctx, owner, mcp.WaitRequest{
		LocalIDs: []string{id},
		Timeout:  time.Second,
	}, nil)
	require.NoError(t, err)
	require.False(t, delivered.TimedOut)
	require.Len(t, delivered.Results, 1)
	require.Equal(t, execution.Completed, delivered.Results[0].Outcome.OrEmpty())
	require.Equal(t, "original", delivered.Results[0].WaitResponse().OrEmpty())
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "hold"), nil, 0o600))

	// Act after the server created the pane but before the client produced its stdout.
	sent := make(chan error, 1)
	go func() {
		sent <- sessions.Send(ctx, mcp.SessionCall{
			Owner: owner,
			ID:    mo.None[string](),
		}, id, "never delivered")
	}()
	control("wait-for", "created")
	lifetime := <-launches
	stopped := make(chan error, 1)
	go func() {
		got, stopErr := sessions.Stop(ctx, owner, id)
		if stopErr == nil && got != execution.Stopped {
			stopErr = fmt.Errorf("stop outcome: %s", got)
		}
		stopped <- stopErr
	}()
	select {
	case <-lifetime.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	control("wait-for", "-S", "receipt")

	// Assert verified cleanup, no second input and an intact answer with no retained resource.
	require.NoError(t, <-stopped)
	require.ErrorIs(t, <-sent, context.Canceled)
	require.Equal(t, "unrelated\n", control("list-sessions", "-F", "#{session_name}"))
	views, err := queries.ReadSessions(ctx, owner, id)
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.False(t, views[0].HasRuntime)
	require.Equal(t, execution.Suspended, views[0].Status)
	require.Equal(t, execution.Completed, views[0].Outcome.OrEmpty())
	require.True(t, views[0].StoppedBy.IsNone())
	require.Equal(t, "original", views[0].Response.OrEmpty())

	// Assert only the pending follow-up is stopped, without inheriting the prior answer.
	current := views[0].Current()
	require.Equal(t, execution.Stopped, current.Outcome.OrEmpty())
	require.Equal(t, branch.Parent, current.StoppedBy.OrEmpty())
	require.True(t, current.Response.IsNone())
	inputs, err := os.ReadFile(filepath.Join(f.dir, "received"))
	require.NoError(t, err)
	require.Equal(t, "original\n", string(inputs))

	// Act and assert that another cold Send succeeds without replaying the canceled input.
	require.NoError(t, sessions.Send(ctx, mcp.SessionCall{
		Owner: owner,
		ID:    mo.None[string](),
	}, id, "continue"))
	outcome, err = sessions.Stop(ctx, owner, id)
	require.NoError(t, err)
	require.Equal(t, execution.Completed, outcome)
	inputs, err = os.ReadFile(filepath.Join(f.dir, "received"))
	require.NoError(t, err)
	require.Equal(t, "original\ncontinue\n", string(inputs))
}

// receiptServer holds one client response after the server has committed creation on the test-only socket.
func receiptServer(t *testing.T, f *fakeTmuxFixture) func(...string) string {
	t.Helper()
	bin, err := exec.LookPath("tmux")
	if errors.Is(err, exec.ErrNotFound) {
		t.Skip("private server requires tmux")
	}
	require.NoError(t, err)
	socket := "subfleet-receipt-" + strings.ToLower(rand.Text())
	f.serverSettingsBytes, err = json.Marshal(serverSettings{Socket: socket})
	require.NoError(t, err)
	control := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
		defer cancel()
		args = append([]string{"-L", socket, "-f", "/dev/null"}, args...)
		output, runErr := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		require.NoError(t, runErr, "%s", output)
		return string(output)
	}
	control("new-session", "-d", "-s", "unrelated", "--", "/bin/sleep", "60")
	t.Cleanup(func() { control("kill-server") })
	const wrapper = `#!/bin/sh
set -eu
client=%q
if [ "$5" = new-session ] && [ -f %q ]; then
  rm %q
  receipt=$("$client" "$@")
  "$client" "$1" "$2" wait-for -S created
  "$client" "$1" "$2" wait-for receipt
  printf '%%s\n' "$receipt"
  exit
fi
exec "$client" "$@"
`
	hold := filepath.Join(f.dir, "hold")
	require.NoError(t, testfs.WriteExecutable(f.fakeTmux, fmt.Appendf(nil, wrapper, bin, hold, hold)))
	const peer = `#!/bin/sh
if [ "${1-}" = --version ]; then echo 1.0.0; exit; fi
exec /bin/cat >>received
`
	require.NoError(t, testfs.WriteExecutable(f.fakeCLI, []byte(peer)))
	return control
}

// receiptDriver acknowledges only complete lines actually read by the controlled peer.
func receiptDriver(t *testing.T, ctrl *gomock.Controller, dir string) *Service {
	t.Helper()
	profile, sess := NewMockProfile(ctrl), NewMockSession(ctrl)
	profile.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	profile.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(sess, nil).AnyTimes()
	sess.EXPECT().Arguments().Return(nil, nil).AnyTimes()
	sess.EXPECT().State().Return(nil, nil).AnyTimes()
	sess.EXPECT().Close().Return(nil).AnyTimes()
	sess.EXPECT().ClassifyPrompt(gomock.Any()).Return(false, nil).AnyTimes()
	sess.EXPECT().Ready(gomock.Any(), gomock.Any()).Return(Readiness{
		Ready:      true,
		WaitingFor: "",
	}, nil).AnyTimes()
	sess.EXPECT().Identity(gomock.Any(), gomock.Any()).Return("native", nil).AnyTimes()
	sess.EXPECT().Idle(gomock.Any(), "native").Return(true, nil).AnyTimes()
	for _, prompt := range []string{"original", "continue"} {
		obs := NewMockObserver(ctrl)
		sess.EXPECT().Begin(gomock.Any(), "native", gomock.Any()).Return(obs, nil)
		obs.EXPECT().Acknowledge(gomock.Any(), "native").DoAndReturn(func(context.Context, string) (string, error) {
			data, err := os.ReadFile(filepath.Join(dir, "received"))
			if strings.HasSuffix(string(data), prompt+"\n") {
				return prompt, nil
			}
			return "", err
		}).AnyTimes()
		obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
			Progress:   nil,
			Checkpoint: prompt,
			Idle:       true,
			Result: mo.Some(Result{
				Response:     prompt,
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
				Progress:     nil,
			}),
		}, nil).AnyTimes()
	}
	return controlledTerminal(t, profile)
}

// receiptExecution assembles real admission, storage and inspection around the controlled terminal.
func receiptExecution(
	t *testing.T, settings executionuc.LaunchSettings, adapter executionuc.Driver,
) (*executionuc.Service, *inspection.Service, *status.Service) {
	t.Helper()
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, registration.New(db).CreateOrchestrator(t.Context(), orchestrator.NewOrchestrator{
		ParentSessionID: mo.None[string](),
		TokenHash:       "test",
		InitializedAt:   time.Now(),
		CWD:             mo.None[string](),
		PhysicalCWD:     mo.None[string](),
		GitCommonDir:    mo.None[string](),
	}))
	roles := catalog.New(config.Config{
		Memory:                    config.MemoryConfig{},
		OrchestratorInstructions:  "",
		Port:                      0,
		Web:                       config.WebConfig{},
		MaxDepth:                  1,
		IdleTTLSeconds:            0,
		LogLevel:                  "",
		LogMaxSizeMiB:             0,
		LogMaxArchives:            0,
		AutoArchiveAfterDays:      0,
		WorktreesDir:              "",
		WorktreeBranchPrefix:      "",
		StateDir:                  "",
		Workflows:                 nil,
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		Orchestrator: config.Permissions{
			Agents: config.Grants{
				All:   true,
				Names: nil,
			},
			Workflows: config.Grants{},
		},
		Backends:             map[string]config.Backend{settings.Role.Backend: settings.Backend},
		Agents:               map[string]config.Agent{settings.Agent: settings.Role},
		ServerDriverSettings: map[driver.Kind][]byte{driver.TmuxSession: settings.ServerSettings},
	}, nil)
	dirs, runs, observations := projectdir.New(hostfile.New()), runstore.New(db), live.New()
	execStore := store.New(db, runs)
	queries := inspection.New(db.Reader)
	workflows := workflow.New(runs, observations, dirs, roles, workflow.ActivationText{})
	sessions := executionuc.New(execStore, queries, dirs, roles, workflows, observations,
		map[driver.Kind]executionuc.Driver{driver.TmuxSession: adapter})
	t.Cleanup(func() { require.NoError(t, sessions.Close(t.Context())) })
	statuses := status.New(queries, execStore, observations, sessions.Shutdown(), time.Now)
	return sessions, queries, statuses
}
