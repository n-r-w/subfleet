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

// TestLegacyImageRead checks that inspection scopes legacy blobs without guessing their media type.
func TestLegacyImageRead(t *testing.T) {
	t.Parallel()
	// Arrange one pre-upgrade-style PNG without a stored MIME type.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `INSERT INTO orchestrators(id,initialized_at_ms) VALUES ('owner',1);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('owner','fixture');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('owner','{}',1,0,'released');
 INSERT INTO managed_image_blobs(owner,part_id,content) VALUES ('owner','part',x'89504e470d0a1a0a');`
		_, err := tx.ExecContext(ctx, seed)
		return err
	}))
	repo := inspection.New(db.Reader)
	// Act and assert that the native lookup leaves legacy detection to the caller.
	blob, err := repo.ReadImage(ctx, "owner", "part")
	require.NoError(t, err)
	require.Equal(t, chat.ImageBlob{
		Data:      []byte("\x89PNG\r\n\x1a\n"),
		MediaType: "",
	}, blob)
	// Act and assert the same part ID is inaccessible outside its owning conversation.
	_, err = repo.ReadImage(ctx, "other", "part")
	require.ErrorIs(t, err, chat.ErrUnknown)
}
