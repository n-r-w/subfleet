//go:build integration

package execution_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/memorydb"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestResumeAfterMemoryRebuild opens stored history and resumes the same native conversation.
func TestResumeAfterMemoryRebuild(t *testing.T) {
	t.Parallel()
	// Arrange a suspended session and an incompatible derived index in one state directory.
	ctx := t.Context()
	dir := t.TempDir()
	db := store.OpenSeededTestDB(t, dir)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('orch-1',1,?1);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('orch-1','Review');
 INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES (?2,'Review',?1,1,1);`,
			dir,
			projectid.Key("", dir),
		)
		return err
	}))
	repo := store.New(db, nil)
	dirs := projectdir.New(hostfile.New())
	cwd, err := dirs.ResolveWorkingDirectory(dir)
	require.NoError(t, err)
	view := reserveSessionAt(t, repo, cwd)
	answerFirstPrompt(t, repo, view, execution.Suspended)

	require.NoError(t, db.Close())
	raw, err := sql.Open("sqlite", filepath.Join(dir, "memory.db"))
	require.NoError(t, err)
	_, err = raw.ExecContext(ctx, `INSERT INTO goose_db_version(version_id, is_applied) VALUES (99, 1)`)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	// Act by rebuilding from durable history, then opening a new connection to the state directory.
	rebuildMemory(t, dir)
	db, err = sqlite.New(ctx, dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	repo = store.New(db, nil)
	reads := inspection.New(db.Reader)
	record, found, err := reads.GetWebSession(ctx, view.ID)
	// Assert the stored session opens with the original identity and answer.
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, view.LocalID, record.View.LocalID)
	signals := live.New()
	saved, err := repo.ReadLaunch(ctx, view.ID)
	require.NoError(t, err)
	ctrl := gomock.NewController(t)
	adapter := NewMockDriver(ctrl)
	handle := NewMockAgentHandle(ctrl)
	var events chan<- uc.DriverEvent
	var epoch uint64
	var launch uc.LaunchRequest
	adapter.EXPECT().PrepareResume(gomock.Any(), saved.Prepared, cwd).Return(saved.Prepared, nil)
	adapter.EXPECT().Launch(gomock.Any(), saved.Prepared, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uc.PreparedLaunch, req uc.LaunchRequest, ch chan<- uc.DriverEvent) (uc.AgentHandle, error) {
			launch = req
			events, epoch = ch, req.Epoch
			return handle, nil
		})
	handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any())

	handle.EXPECT().Submit(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, input uc.Input, _ bool) error {
			if err := uc.NewBarrierEvent(uc.InputSent, epoch).
				ForAttempt(input.AttemptID).
				Publish(ctx, events); err != nil {
				return err
			}

			return uc.NewBarrierEvent(uc.TurnAccepted, epoch).ForAttempt(input.AttemptID).Publish(ctx, events)
		})
	handle.EXPECT().Close()
	flows := workflow.New(nil, signals, nil, catalog.New(config.Config{}, nil), workflow.ActivationText{})
	svc := uc.New(repo, reads, dirs, nil, flows, signals, map[driver.Kind]uc.Driver{driver.ACP: adapter})
	defer func() { require.NoError(t, svc.Close()) }()
	parent := status.New(reads, repo, signals, svc.Shutdown(), time.Now)

	call := mcp.SessionCall{
		Owner: "orch-1",
		ID:    mo.None[string](),
	}

	prior, err := parent.Wait(ctx, call.Owner, mcp.WaitRequest{
		LocalIDs: []string{view.LocalID},
		Timeout:  time.Second,
	}, nil)
	require.NoError(t, err)
	require.Len(t, prior.Results, 1)
	require.Equal(t, "prior", prior.Results[0].WaitResponse().OrEmpty())

	// Act by sending the next prompt through the cold execution service.
	require.NoError(t, svc.Send(ctx, call, view.LocalID, "continue"))
	// Assert the driver resumed the saved backend rather than creating a new session.
	require.Equal(t, view.ID, launch.ID)
	require.Equal(t, "native", launch.BackendID)
}

// rebuildMemory waits for the explicit rebuild to restore healthy storage.
func rebuildMemory(t *testing.T, dir string) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	index := memorydb.New(ctx, dir)
	defer func() { require.NoError(t, index.Close()) }()
	require.Error(t, index.StorageError())
	svc := memory.New(index, inspection.New(db.Reader), nil, nil, nil, config.MemoryConfig{
		Enabled:    true,
		Embeddings: mo.None[config.MemoryEmbeddingsConfig](),
		Reranker:   mo.None[config.MemoryRerankerConfig](),
	})
	defer func() { require.NoError(t, svc.Close(ctx)) }()
	require.NoError(t, svc.Rebuild(ctx))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		progress, err := svc.Status(ctx, false, mo.None[string]())
		require.NoError(c, err)
		require.False(c, progress.Index.Rebuilding)
		require.True(c, progress.Index.StorageError.IsNone())
		require.NoError(c, index.StorageError())
		require.Positive(c, progress.Index.ChunksTotal)
	}, 3*time.Second, 10*time.Millisecond)
}
