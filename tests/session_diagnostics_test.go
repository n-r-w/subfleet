//go:build integration

package tests

import (
	"context"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/repository/inspection"

	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"

	"github.com/stretchr/testify/require"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/testutil/sqliteseed"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	statusuc "github.com/n-r-w/subfleet/internal/usecase/status"
	codexfixture "github.com/n-r-w/subfleet/tests/internal/fixtures/codex"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// TestLiveSessionViewKeepsSQLiteRollbackCause checks the operator-facing view before daemon shutdown.
func TestLiveSessionViewKeepsSQLiteRollbackCause(t *testing.T) {
	t.Parallel()
	// Arrange the distinct commit barriers and their original injected SQLite errors.
	const piTrigger = `CREATE TRIGGER reject_acceptance BEFORE INSERT ON session_events
		WHEN NEW.kind = 'turn_accepted' BEGIN SELECT RAISE(ABORT, 'fixture rejected acceptance'); END`
	const codexTrigger = `CREATE TRIGGER reject_binding BEFORE INSERT ON session_events
		WHEN NEW.kind = 'backend_session_bound' BEGIN SELECT RAISE(ABORT, 'fixture rejected Codex binding!'); END`
	const setupTimeout = 30 * time.Second
	// Migrate once and close both pools before copying the seed to the isolated cases.
	seed := t.TempDir()
	seedCtx, cancelSeed := context.WithTimeout(t.Context(), setupTimeout)
	err := sqliteseed.Create(seedCtx, seed)
	cancelSeed()
	require.NoError(t, err)
	for _, tc := range []struct {
		fixture string
		trigger string
		cause   string
		lastSeq int64
	}{
		{fixture: "pi", trigger: piTrigger, cause: "fixture rejected acceptance", lastSeq: 3},
		{fixture: "codex", trigger: codexTrigger, cause: "fixture rejected Codex binding!", lastSeq: 1},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			t.Parallel()
			// Arrange the controlled peer, real SQLite repository and a trigger at the selected barrier.
			setup, cancelSetup := context.WithTimeout(t.Context(), setupTimeout)
			defer cancelSetup()
			h := newRuntimeCase(t, "")
			cwd := prepareDiagnosticPeer(t, setup, h, tc.fixture)
			cfg, err := h.daemon.LoadConfig()
			require.NoError(t, err)
			require.NoError(t, sqliteseed.Copy(cfg.StateDir, seed))
			db, err := sqlite.New(setup, cfg.StateDir)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			repo := executionrepo.New(db, nil)
			queries := inspection.New(db.Reader)
			dirs := projectdir.New(hostfile.New())
			cat := catalog.New(cfg, nil)
			observations := live.New()
			sessions := executionuc.New(
				repo,
				queries,
				dirs,
				cat,
				nil,
				observations,
				map[driver.Kind]executionuc.Driver{
					driver.PiRPC: pi.New(), driver.CodexAppServer: codex.New("test"),
				},
			)
			t.Cleanup(func() { require.NoError(t, sessions.Close(t.Context())) })
			orchestrators := orchestrator.New(registration.New(db), dirs, observations, time.Now)
			statusSvc := statusuc.New(queries, repo, observations, sessions.Shutdown(), time.Now)
			access := mo.None[string]()
			token, _, err := orchestrators.Initialize(setup, access, mo.None[string]())
			require.NoError(t, err)
			actor, err := orchestrators.VerifyOrchestrator(setup, delegation.Credentials{
				SessionID: access,
				Token:     token,
			})
			require.NoError(t, err)
			err = h.daemon.ExecSetupSQL(setup, tc.trigger)
			require.NoError(t, err)

			// Act through the session use case and read both live and committed state after the failed start.
			ownerID := actor.OrchestratorID.MustGet()
			action, cancelAction := context.WithTimeout(t.Context(), harness.Timeout)
			defer cancelAction()
			id, startErr := sessions.Start(action, mcp.SessionCall{
				Owner: ownerID,
				ID:    mo.None[string](),
			}, actor, mcp.StartRequest{
				Agent:       "worker",
				CWD:         cwd,
				Description: "rollback",
				Prompt:      "test prompt",
			})
			cancelAction()
			statusCtx, cancelStatus := context.WithTimeout(t.Context(), harness.Timeout)
			defer cancelStatus()
			live, err := statusSvc.Status(statusCtx, ownerID, "sf-1")
			require.NoError(t, err, "read live status after start returned %v", startErr)
			cancelStatus()
			committedCtx, cancelCommitted := context.WithTimeout(t.Context(), harness.Timeout)
			defer cancelCommitted()
			committed, err := queries.ReadSessions(committedCtx, "orch-1", "sf-1")
			require.NoError(t, err, "read committed state after start returned %v", startErr)

			// Assert the rejected event did not advance SQLite and the live view retains the original error.
			require.Error(t, startErr)
			require.Empty(t, id)
			require.Len(t, committed, 1)
			require.Equal(t, execution.Starting, committed[0].Status)
			require.Equal(t, tc.lastSeq, committed[0].LastSeq)
			require.Len(t, live, 1)
			require.Equal(t, execution.Error, live[0].Status)
			require.Equal(t, committed[0].LastSeq, live[0].LastSeq)
			failure, ok := live[0].Failure.Get()
			require.True(t, ok)
			require.ErrorContains(t, failure, tc.cause)
			require.EqualError(t, startErr, failure.Error())
			require.ErrorIs(t, startErr, failure.Cause)
		})
	}
}

// prepareDiagnosticPeer installs the controlled executable and returns its test-owned working directory.
func prepareDiagnosticPeer(t *testing.T, ctx context.Context, h *runtimeCase, fixture string) string {
	t.Helper()
	_, err := prepare(ctx, h, prepareRequest{
		Fixture: fixture,
		YAML:    "",
	})
	require.NoError(t, err)
	if fixture == "codex" {
		_, err = h.codex.Install(ctx, struct{}{})
		require.NoError(t, err)
		workdir, workErr := h.codex.Workdir(ctx, codexfixture.WorkdirRequest{})
		require.NoError(t, workErr)
		return workdir.(map[string]string)["cwd"]
	}
	_, err = preparePi(ctx, h, struct{}{})
	require.NoError(t, err)
	gate, err := h.pi.Gate(ctx, struct {
		BeforeAck string `json:"before_ack"`
	}{BeforeAck: ""})
	require.NoError(t, err)
	return gate.(map[string]any)["cwd"].(string)
}
