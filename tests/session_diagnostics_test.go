//go:build integration

package tests

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/app"
	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/pi"
	"github.com/n-r-w/subfleet-go/internal/repository/projectdir"
	repository "github.com/n-r-w/subfleet-go/internal/repository/session"
	"github.com/n-r-w/subfleet-go/internal/usecase/catalog"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// TestLiveSessionViewKeepsSQLiteRollbackCause checks the operator-facing view before daemon shutdown.
func TestLiveSessionViewKeepsSQLiteRollbackCause(t *testing.T) {
	t.Parallel()
	// Arrange a real SQLite repository and a controlled peer whose acknowledgment cannot commit.
	ctx, cancel := context.WithTimeout(t.Context(), fixtureTimeout)
	defer cancel()
	h := (suite{}).NewCaseHarness(t, struct{}{})
	_, err := prepare(ctx, h, prepareRequest{Fixture: "pi", YAML: ""})
	require.NoError(t, err)
	_, err = preparePi(ctx, h, struct{}{})
	require.NoError(t, err)
	gate, err := makePiGate(ctx, h, struct {
		BeforeAck string `json:"before_ack"`
	}{BeforeAck: ""})
	require.NoError(t, err)
	cfg, err := app.LoadConfig(filepath.Join(h.dir, configFile))
	require.NoError(t, err)
	repo, err := repository.New(ctx, cfg.StateDir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })
	delegation := session.New(repo, projectdir.New(), catalog.New(cfg, nil), map[driver.Kind]session.Driver{
		driver.PiRPC: pi.New(),
	})
	t.Cleanup(func() { require.NoError(t, delegation.Close()) })
	owner, err := delegation.Initialize(ctx)
	require.NoError(t, err)
	db, err := openCaseDB(h)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const trigger = `CREATE TRIGGER reject_acceptance BEFORE INSERT ON session_events
		WHEN NEW.kind = 'turn_accepted' BEGIN SELECT RAISE(ABORT, 'fixture rejected acceptance'); END`
	_, err = db.ExecContext(ctx, trigger)
	require.NoError(t, err)

	// Act through the session use case and read the view after Start reports the failed commit.
	id, startErr := delegation.Start(ctx, mcp.StartRequest{
		Token: owner.Token, Caller: cfg.Callers.Default, Depth: 0, Agent: "worker",
		CWD: gate.(map[string]any)["cwd"].(string), Description: "rollback", Prompt: "test prompt",
	})
	live, err := delegation.Status(ctx, owner.Token, "sf-1")
	require.NoError(t, err)
	committed, err := repo.ReadSessions(ctx, "orch-1", "sf-1")
	require.NoError(t, err)

	// Assert the rejected event neither advances the committed sequence nor masks the storage cause in the live view.
	require.Error(t, startErr)
	require.Empty(t, id)
	require.Len(t, committed, 1)
	require.Equal(t, state.Starting, committed[0].Status)
	require.EqualValues(t, 3, committed[0].LastSeq)
	require.Len(t, live, 1)
	require.Equal(t, state.Error, live[0].Status)
	require.Equal(t, committed[0].LastSeq, live[0].LastSeq)
	failure, ok := live[0].Failure.Get()
	require.True(t, ok)
	require.Contains(t, failure.Message, "fixture rejected acceptance")
	require.Equal(t, startErr.Error(), failure.Message)
}
