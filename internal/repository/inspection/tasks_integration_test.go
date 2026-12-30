//go:build integration

package inspection_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestListTaskRowsHydratesAdmittedNativeAction verifies navigation rows populate State.Active while a native
// command is admitted and clear it once the operation completes.
func TestListTaskRowsHydratesAdmittedNativeAction(t *testing.T) {
	t.Parallel()
	// Arrange a ready managed chat with an admitted standalone native command operation.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,managed_epoch)
 VALUES ('chat-native','tok',1,1);
 INSERT INTO managed_chats(orchestrator_id,configuration,title,controls)
 VALUES ('chat-native','coding','Run command','{}');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES ('chat-native','{}',1,0,'` + chat.Ready + `');
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,disposition)
 VALUES ('op-native','` + chat.Native + `','chat-native','d','chat-native',1,'` + chat.Admitted + `')`
		_, err := tx.ExecContext(ctx, fixture)
		return err
	}))
	repo := inspection.New(db.Reader)

	// Act by reading navigation rows while the native operation is admitted.
	nav, err := repo.ListTaskRows(ctx, nil)
	require.NoError(t, err)

	// Assert the ready chat reports active work via State.Active.
	require.Len(t, nav.Tasks, 1)
	state, ok := nav.Tasks[0].Chat.Get()
	require.True(t, ok)
	require.True(t, state.HasWork())
	require.True(t, state.Active.IsSome())
	require.Equal(t, "op-native", state.Active.MustGet().ID)
	require.Equal(t, chat.Native, state.Active.MustGet().Kind)

	// Act by settling the native operation and reading navigation rows again.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE managed_operations SET disposition='completed' WHERE id='op-native'`)
		return err
	}))
	nav, err = repo.ListTaskRows(ctx, nil)
	require.NoError(t, err)

	// Assert the settled ready chat no longer reports active work.
	require.Len(t, nav.Tasks, 1)
	state, ok = nav.Tasks[0].Chat.Get()
	require.True(t, ok)
	require.False(t, state.HasWork())
	require.True(t, state.Active.IsNone())
}
