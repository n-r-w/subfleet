//go:build integration

package sqlite

import (
	"database/sql"
	"encoding/json/v2"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestManagedImageLimitsMigration upgrades v032 state without losing queue holds or legacy binaries.
func TestManagedImageLimitsMigration(t *testing.T) {
	t.Parallel()
	// Arrange an actual v032 database with a released chat, saved controls, and pending attachments.
	ctx := t.Context()
	dir := t.TempDir()
	legacy, err := sql.Open(driverName, filepath.Join(dir, databaseFile))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, legacy.Close()) })
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, legacy, migrations, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 32)
	require.NoError(t, err)
	const saved = `INSERT INTO orchestrators(id,initialized_at_ms) VALUES ('vision-owner',1),('text-owner',2);
 INSERT INTO managed_chats(orchestrator_id,configuration,controls) VALUES
 ('vision-owner','vision','{
   "Capabilities":{
     "ImageCounts":{"":4,"vision":3,"text":0},"ImageBytes":123,"Revision":9,"Effective":{"Model":"vision"}
   },
   "Desired":{"Model":"text"},"Paused":true,"EditOwner":"editor","LastID":1,
   "QueueRevision":3,"SettingsRevision":5,"UsedRevision":4,
   "EncodedOverflow":"too large","EncodedOverflowModel":"vision"
 }'),
 ('text-owner','text','{"Capabilities":{"ImageCounts":{"text":0},"ImageBytes":0,"Revision":1}}');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES ('vision-owner','{}',1,1,'released');
 INSERT INTO managed_messages(owner,id,revision,body,pending,images) VALUES
 ('vision-owner',1,2,'queued',1,'[
   {"ID":"png","MediaType":"image/png","Size":8},{"ID":"jpeg","MediaType":"image/jpeg","Size":3}
 ]');
 INSERT INTO managed_image_blobs(owner,part_id,content) VALUES
 ('vision-owner','png',x'89504e470d0a1a0a'),('vision-owner','jpeg',x'ffd8ff');`
	_, err = legacy.ExecContext(ctx, saved)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	// Act by opening the database through the current startup path.
	db, err := New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// Assert the upgraded document stores an object, the obsolete fields are removed, and independent controls survive.
	var data, kind string
	var removed bool
	err = db.Reader.QueryRowContext(ctx, `SELECT controls, json_type(controls,'$.Capabilities.Images'),
  json_type(controls,'$.Capabilities.ImageCounts') IS NULL AND json_type(controls,'$.Capabilities.ImageBytes') IS NULL
  FROM managed_chats WHERE orchestrator_id='vision-owner'`).Scan(&data, &kind, &removed)
	require.NoError(t, err)
	require.Equal(t, "object", kind)
	require.True(t, removed)
	var controls chat.Controls
	require.NoError(t, json.Unmarshal([]byte(data), &controls))
	supported := chat.ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.None[int32](),
	}
	require.Equal(t, map[string]chat.ImageLimits{"": supported, "vision": supported}, controls.Capabilities.Images)
	require.Equal(t, int64(9), controls.Capabilities.Revision)
	require.Equal(t, "vision", controls.Capabilities.Effective.OrEmpty().Model)
	require.Equal(t, "text", controls.Desired.OrEmpty().Model)
	require.True(t, controls.Paused)
	require.Equal(t, "editor", controls.EditOwner)
	require.Equal(t, int64(3), controls.QueueRevision)
	require.Equal(t, int64(5), controls.SettingsRevision)
	require.Equal(t, int64(4), controls.UsedRevision)
	require.Empty(t, controls.EncodedOverflow)
	require.Empty(t, controls.EncodedOverflowModel)
	const textImages = `SELECT json_extract(controls,'$.Capabilities.Images')
 FROM managed_chats WHERE orchestrator_id='text-owner'`
	err = db.Reader.QueryRowContext(ctx, textImages).Scan(&data)
	require.NoError(t, err)
	require.JSONEq(t, `{}`, data)
	var status, body string
	var pending bool
	var imagesJSON string
	var acceptedAt sql.NullInt64
	const queued = `SELECT status,body,pending,images,accepted_at_ms
 FROM managed_conversations JOIN managed_messages USING(owner) WHERE owner='vision-owner'`
	err = db.Reader.QueryRowContext(ctx, queued).Scan(&status, &body, &pending, &imagesJSON, &acceptedAt)
	require.NoError(t, err)
	require.Equal(t, chat.Released, status)
	require.Equal(t, "queued", body)
	require.True(t, pending)
	require.False(t, acceptedAt.Valid)
	require.Zero(t, controls.EditItemID)

	// Act by evaluating Queue recovery with an otherwise eligible text-only item.
	var held chat.State
	held.Status, held.Controls = chat.Released, controls
	held.Queue = []chat.Message{held.NewMessage(body, nil)}
	_, resumed := held.Claim(true)
	// Assert the migrated owner with no known target still fences the entire Queue.
	require.False(t, resumed)

	var images []chat.Image
	require.NoError(t, json.Unmarshal([]byte(imagesJSON), &images))
	require.Len(t, images, 2)
	require.Equal(t, int64(8), images[0].Size)
	const blobQuery = `SELECT content,media_type FROM managed_image_blobs WHERE owner='vision-owner' AND part_id=?`
	for part, want := range map[string][]byte{"png": []byte("\x89PNG\r\n\x1a\n"), "jpeg": {0xff, 0xd8, 0xff}} {
		var blob chat.ImageBlob
		err = db.Reader.QueryRowContext(ctx, blobQuery, part).Scan(&blob.Data, &blob.MediaType)
		require.NoError(t, err)
		require.Equal(t, chat.ImageBlob{
			Data:      want,
			MediaType: "",
		}, blob)
	}
}

// TestFreshManagedImageSchema checks new databases start with the upgraded blob schema.
func TestFreshManagedImageSchema(t *testing.T) {
	t.Parallel()
	// Act by starting with an empty state directory.
	db, err := New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// Assert the new column is required and defaults to the legacy empty MIME marker.
	var defaultValue string
	const schema = `SELECT dflt_value FROM pragma_table_info('managed_image_blobs')
 WHERE name='media_type' AND type='TEXT' AND "notnull"=1`
	err = db.Reader.QueryRowContext(t.Context(), schema).Scan(&defaultValue)
	require.NoError(t, err)
	require.Equal(t, "''", defaultValue)
}
