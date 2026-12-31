//go:build integration

package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestChatTitleProvenanceMigration preserves existing sessions and backfills titled chats as manual.
func TestChatTitleProvenanceMigration(t *testing.T) {
	t.Parallel()
	// Arrange a v038 database with one titled managed chat, one untitled managed chat, and a session.
	ctx, dir := t.Context(), t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "subfleet.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, legacy.Close()) })
	provider, err := goose.NewProvider(
		goose.DialectSQLite3,
		legacy,
		os.DirFS("migrations"),
		goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 38)
	require.NoError(t, err)
	const seedPre039 = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd)
 VALUES ('orch_titled','tok1',10,'/tmp/repo'),('orch_untitled','tok2',20,'/tmp/repo');
 INSERT INTO managed_chats(orchestrator_id,configuration,title)
 VALUES ('orch_titled','coding','Existing Manual Title'),('orch_untitled','coding',NULL);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sess_keep','orch_titled','local','','','','','','/tmp/repo','','finished',1,1,'','',10,10,10,'{}','{}');`
	_, err = legacy.ExecContext(ctx, seedPre039)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	// Act by opening the database through startup migrations to apply migration 039.
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Assert pre-existing session and titles survived, titled chats became manual, and untitled stayed empty.
	var title sql.NullString
	var source string
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			ctx,
			`SELECT title, title_source FROM managed_chats WHERE orchestrator_id='orch_titled'`,
		).Scan(&title, &source),
	)
	require.True(t, title.Valid)
	require.Equal(t, "Existing Manual Title", title.String)
	require.Equal(t, chat.TitleSourceManual, source)

	require.NoError(
		t,
		db.Reader.QueryRowContext(
			ctx,
			`SELECT title, title_source FROM managed_chats WHERE orchestrator_id='orch_untitled'`,
		).Scan(&title, &source),
	)
	require.False(t, title.Valid)
	require.Equal(t, chat.TitleSourceNone, source)

	var sessionID string
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT id FROM sessions WHERE id='sess_keep'`).Scan(&sessionID),
	)
	require.Equal(t, "sess_keep", sessionID)
}
