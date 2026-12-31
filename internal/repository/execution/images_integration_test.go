//go:build integration

package execution_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedImagePersistence verifies transactional upload storage and its two retrieval contracts.
func TestManagedImagePersistence(t *testing.T) {
	t.Parallel()
	// Arrange an idle saved conversation and a WebP upload with unknown dimensions.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,managed_epoch)
 VALUES ('owner',1,'/fixture',1);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('owner','fixture');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('owner','{}',1,0,'released');`
		_, err := tx.ExecContext(ctx, seed)
		return err
	}))
	repo := execution.New(db, nil)
	reads := inspection.New(db.Reader)
	data := []byte("RIFF\x18\x00\x00\x00WEBPVP8 ")
	metadata := chat.Image{
		ID:        "part",
		MediaType: "image/webp",
		Size:      int64(len(data)),
		Width:     0,
		Height:    0,
	}
	input := chat.ImageInput{
		Image: metadata,
		Data:  data,
	}
	// Act by committing the upload with its pending message and reading it from both repositories.
	_, _, err = repo.ChangeChat(
		ctx,
		"owner",
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r uc.ManagedRecord) (uc.ManagedChange, error) {
			message := r.State.NewMessage("look", []chat.Image{input.Image})
			return uc.ManagedChange{
				OutputOnly:          false,
				Uploads:             []chat.ImageInput{input},
				Record:              r,
				Bind:                "",
				Title:               "",
				Revoke:              false,
				Event:               "",
				Item:                chat.Item{},
				FinishOpen:          "",
				FinishInput:         "",
				Following:           mo.None[uc.ManagedRecord](),
				Pending:             mo.Some(message),
				Restored:            nil,
				Remove:              false,
				CompactionResult:    "",
				CompactionError:     "",
				ActionResult:        "",
				ActionError:         "",
				Workflow:            mo.None[workflow.Run](),
				NewCorrection:       mo.None[chat.Correction](),
				UpdatedCorrection:   mo.None[chat.Correction](),
				AuthorizeCorrection: "",
				PlaceCorrections:    false,
				ReturnedAttempt:     false,
				SaveDefault:         mo.None[uc.OrchestratorDefaultUpdate](),
				SaveCatalog:         mo.None[uc.OrchestratorCatalogUpdate](),
			}, nil
		},
	)
	require.NoError(t, err)
	wire, err := repo.ReadImage(ctx, "owner", "part")
	require.NoError(t, err)
	blob, err := reads.ReadImage(ctx, "owner", "part")
	require.NoError(t, err)
	// Assert the dispatch side sees raw bytes and the browser side also sees the recorded MIME type.
	require.Equal(t, data, wire)
	require.Equal(t, chat.ImageBlob{
		Data:      data,
		MediaType: input.MediaType,
	}, blob)
}
