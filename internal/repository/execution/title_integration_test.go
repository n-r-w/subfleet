//go:build integration

package execution_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestChatTitleProvenanceAndCAS checks fallback winning attempt, refused-first-attempt retry, and CAS precedence.
func TestChatTitleProvenanceAndCAS(t *testing.T) {
	t.Parallel()
	// Arrange a freshly reserved managed chat in SQLite.
	ctx := t.Context()
	db, writer := openStores(t)
	_, err := writer.ExecContext(ctx, `DELETE FROM orchestrators WHERE id='orch-1'`)
	require.NoError(t, err)
	repo := store.New(db, nil)

	reserve := func(opID, verifier string) string {
		t.Helper()
		rec, err := repo.ReserveChat(ctx, chat.Intent{
			ID:     opID,
			Kind:   chat.Create,
			Target: "",
			Digest: "d-" + opID,
		}, executionuc.Reservation{
			Configuration: "coding",
			Origin: delegation.Origin{
				Initiator:    config.Orchestrator,
				CWD:          "/tmp/repo",
				PhysicalCWD:  "/tmp/repo",
				GitCommonDir: mo.None[string](),
			},
			Project: workspace.Project{
				MemoryExcluded: false,
				Key:            projectid.Key("", "/tmp/repo"),
				Name:           "repo",
				RootPath:       "/tmp/repo",
				GitCommonDir:   mo.None[string](),
				Explicit:       true,
				DisplayName:    mo.None[string](),
				SetupScript:    mo.None[string](),
				CreatedAtMs:    0,
				UpdatedAtMs:    0,
			},
			WorktreeID: mo.None[string](),
			Settings:   executionuc.ManagedSettings{},
			Run:        mo.None[workflow.Run](),
		}, verifier)
		require.NoError(t, err)
		return rec.Receipt.TaskID
	}

	managedChange := func(r executionuc.ManagedRecord, title string) executionuc.ManagedChange {
		var c executionuc.ManagedChange
		c.Record = r
		c.Title = title
		return c
	}
	userMsg := func(id int64, text string) chat.Message {
		return chat.Message{
			ID:       id,
			Revision: 1,
			Text:     text,
			Binding:  mo.None[chat.PromptBinding](),
			Images:   nil,
		}
	}

	taskID := reserve("op-create-1", "v1")

	// Act by creating attempt 1 as refused, then acknowledging attempt 2.
	rec1, err := repo.ChangeChat(ctx, taskID, mo.None[chat.Intent](), mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Status = chat.Working
			r.State.Version.AttemptID = 1
			r.State.Delivery = execution.Dispatching
			r.Messages = []chat.Message{userMsg(1, "Refused first prompt")}
			return managedChange(r, ""), nil
		})
	require.NoError(t, err)
	require.Zero(t, rec1.Receipt.InitialTitleAttempt)

	_, err = repo.ChangeChat(ctx, taskID, mo.None[chat.Intent](), mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Status = chat.Ready
			r.State.Delivery = execution.Refused
			r.State.Outcome = mo.Some(execution.Failed)
			return managedChange(r, ""), nil
		})
	require.NoError(t, err)

	rec2, err := repo.ChangeChat(ctx, taskID, mo.None[chat.Intent](), mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Status = chat.Working
			r.State.Version.AttemptID = 2
			r.State.Delivery = execution.Dispatching
			r.State.Outcome = mo.None[execution.Outcome]()
			r.Messages = []chat.Message{userMsg(2, "Accepted second prompt\nWith details")}
			return managedChange(r, ""), nil
		})
	require.NoError(t, err)
	require.Zero(t, rec2.Receipt.InitialTitleAttempt)

	ackRec, err := repo.ChangeChat(ctx, taskID, mo.None[chat.Intent](), mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Delivery = execution.Acknowledged
			return managedChange(r, ""), nil
		})
	require.NoError(t, err)

	// Assert attempt 2 won the fallback title and set title_source='fallback'.
	require.Equal(t, int64(2), ackRec.Receipt.InitialTitleAttempt)
	var title, source string
	var revBefore int64
	require.NoError(t, db.Reader.QueryRowContext(
		ctx,
		`SELECT mc.title, mc.title_source, c.revision FROM managed_chats mc
		 JOIN managed_conversations c ON c.owner = mc.orchestrator_id WHERE mc.orchestrator_id = ?`,
		taskID,
	).Scan(&title, &source, &revBefore))
	require.Equal(t, "Accepted second prompt", title)
	require.Equal(t, chat.TitleSourceFallback, source)

	// Act by applying a generated title via CAS.
	applied, err := repo.ApplyGeneratedTitle(ctx, taskID, "Generated concise title")
	require.NoError(t, err)
	require.True(t, applied)

	// Assert title and provenance updated without advancing managed_conversations.revision.
	var revAfter int64
	require.NoError(t, db.Reader.QueryRowContext(
		ctx,
		`SELECT mc.title, mc.title_source, c.revision FROM managed_chats mc
		 JOIN managed_conversations c ON c.owner = mc.orchestrator_id WHERE mc.orchestrator_id = ?`,
		taskID,
	).Scan(&title, &source, &revAfter))
	require.Equal(t, "Generated concise title", title)
	require.Equal(t, chat.TitleSourceGenerated, source)
	require.Equal(t, revBefore, revAfter)

	// Assert a second generated title cannot overwrite an already-generated title.
	appliedAgain, err := repo.ApplyGeneratedTitle(ctx, taskID, "Late overwrite")
	require.NoError(t, err)
	require.False(t, appliedAgain)

	// Arrange a second chat with fallback title, then manually rename it to the exact same text.
	sameTextID := reserve("op-create-2", "v2")
	_, err = repo.ChangeChat(ctx, sameTextID, mo.None[chat.Intent](), mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Status = chat.Working
			r.State.Version.AttemptID = 1
			r.State.Delivery = execution.Dispatching
			r.Messages = []chat.Message{userMsg(1, "Keep exact fallback")}
			return managedChange(r, ""), nil
		})
	require.NoError(t, err)
	_, err = repo.ChangeChat(ctx, sameTextID, mo.None[chat.Intent](), mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Delivery = execution.Acknowledged
			return managedChange(r, ""), nil
		})
	require.NoError(t, err)

	// Act by manually renaming to the identical fallback text and then racing ApplyGeneratedTitle.
	_, err = repo.ChangeChat(ctx, sameTextID, mo.Some(chat.Intent{
		ID:     "op-rename-same",
		Kind:   chat.Rename,
		Target: sameTextID,
		Digest: "d-rename-same",
	}), mo.None[string](), func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
		return managedChange(r, "Keep exact fallback"), nil
	})
	require.NoError(t, err)

	raced, err := repo.ApplyGeneratedTitle(ctx, sameTextID, "Should not replace manual")
	require.NoError(t, err)
	missing, err := repo.ApplyGeneratedTitle(ctx, "deleted-chat", "No row")
	require.NoError(t, err)

	// Assert manual rename set title_source='manual', blocked CAS, and unknown chat returned false.
	require.False(t, raced)
	require.False(t, missing)
	require.NoError(t, db.Reader.QueryRowContext(
		ctx,
		`SELECT title, title_source FROM managed_chats WHERE orchestrator_id = ?`,
		sameTextID,
	).Scan(&title, &source))
	require.Equal(t, "Keep exact fallback", title)
	require.Equal(t, chat.TitleSourceManual, source)
}

// TestLoadFirstPromptResolvesProjectsAndImageManifest checks position 0, image counts, and project label resolution.
func TestLoadFirstPromptResolvesProjectsAndImageManifest(t *testing.T) {
	t.Parallel()
	// Arrange registered Git project (with display_name), worktree, unregistered plain dir, and pathless chat.
	ctx := t.Context()
	db, writer := openStores(t)
	_, err := writer.ExecContext(ctx, `DELETE FROM orchestrators WHERE id='orch-1'`)
	require.NoError(t, err)
	repo := store.New(db, nil)

	const gitCommon = "/tmp/alpha/.git"
	const gitRoot = "/tmp/alpha"
	const worktreePath = "/tmp/worktrees/alpha-feat"
	const unregisteredDir = "/tmp/scratch-dir"
	gitKey := projectid.Key(gitCommon, gitRoot)

	err = db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `
			INSERT INTO projects(key,name,display_name,root_path,git_common_dir,explicit,created_at_ms,updated_at_ms)
			VALUES (?1,'alpha','Alpha Studio',?2,?3,1,1,1);
			INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms)
			VALUES ('wt-1',?1,?4,'managed','ready',1,1);

			INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd,git_common_dir,worktree_id) VALUES
			 ('chat-main','t1',1,?2,?2,?3,NULL),
			 ('chat-wt','t2',2,?4,?4,?3,'wt-1'),
			 ('chat-plain','t3',3,?5,?5,NULL,NULL),
			 ('chat-pathless','t4',4,NULL,NULL,NULL,NULL);

			INSERT INTO managed_chats(orchestrator_id,configuration,title,title_source) VALUES
			 ('chat-main','coding','Main prompt','fallback'),
			 ('chat-wt','coding','WT prompt','fallback'),
			 ('chat-plain','coding','Plain prompt','fallback'),
			 ('chat-pathless','coding','Pathless prompt','fallback');

			INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES
			 ('chat-main','{}',1,1,'working'),
			 ('chat-wt','{}',1,1,'working'),
			 ('chat-plain','{}',1,1,'working'),
			 ('chat-pathless','{}',1,1,'working');

			INSERT INTO managed_attempts(owner,id,delivery,queued,selection) VALUES
			 ('chat-main',1,'acknowledged',0,'{}'),
			 ('chat-wt',1,'acknowledged',0,'{}'),
			 ('chat-plain',1,'acknowledged',0,'{}'),
			 ('chat-pathless',1,'acknowledged',0,'{}');

			INSERT INTO managed_messages(owner,id,revision,body,pending,images) VALUES
			 ('chat-main',1,1,'Full main body',0,?6),
			 ('chat-main',2,1,'Second member ignored',0,'[]'),
			 ('chat-wt',1,1,'Worktree body',0,'[]'),
			 ('chat-plain',1,1,'Plain body',0,'null'),
			 ('chat-pathless',1,1,'Pathless body',0,'[]');

			INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id) VALUES
			 ('chat-main',1,0,1,'u1'),
			 ('chat-main',1,1,2,'u2'),
			 ('chat-wt',1,0,1,'u1'),
			 ('chat-plain',1,0,1,'u1'),
			 ('chat-pathless',1,0,1,'u1');
		`
		const twoImages = `[{"id":"img-1","name":"a.png","media_type":"image/png","size_bytes":10},` +
			`{"id":"img-2","name":"b.png","media_type":"image/png","size_bytes":20}]`
		_, execErr := tx.ExecContext(
			ctx, seed, gitKey, gitRoot, gitCommon, worktreePath, unregisteredDir, twoImages,
		)
		return execErr
	})
	require.NoError(t, err)

	// Act by loading the first prompt record for each chat and an unknown chat.
	mainRec, mainOK, err := repo.LoadFirstPrompt(ctx, "chat-main", 1)
	require.NoError(t, err)
	wtRec, wtOK, err := repo.LoadFirstPrompt(ctx, "chat-wt", 1)
	require.NoError(t, err)
	plainRec, plainOK, err := repo.LoadFirstPrompt(ctx, "chat-plain", 1)
	require.NoError(t, err)
	pathlessRec, pathlessOK, err := repo.LoadFirstPrompt(ctx, "chat-pathless", 1)
	require.NoError(t, err)
	_, missingOK, err := repo.LoadFirstPrompt(ctx, "chat-missing", 1)
	require.NoError(t, err)

	// Assert position 0 body, manifest image count (without blobs), registered key, and visible project labels.
	require.True(t, mainOK)
	require.Equal(t, "Full main body", mainRec.Body)
	require.Equal(t, 2, mainRec.ImageCount)
	require.Equal(t, chat.TitleSourceFallback, mainRec.TitleSource)
	require.Equal(t, mo.Some(gitKey), mainRec.ProjectKey)
	require.Equal(t, "Alpha Studio", mainRec.ProjectName)

	require.True(t, wtOK)
	require.Equal(t, "Worktree body", wtRec.Body)
	require.Zero(t, wtRec.ImageCount)
	require.Equal(t, mo.Some(gitKey), wtRec.ProjectKey)
	require.Equal(t, "Alpha Studio", wtRec.ProjectName)

	require.True(t, plainOK)
	require.Equal(t, "Plain body", plainRec.Body)
	require.Zero(t, plainRec.ImageCount)
	require.True(t, plainRec.ProjectKey.IsNone())
	require.Equal(t, "scratch-dir", plainRec.ProjectName)

	require.True(t, pathlessOK)
	require.Equal(t, "Pathless body", pathlessRec.Body)
	require.True(t, pathlessRec.ProjectKey.IsNone())
	require.Empty(t, pathlessRec.ProjectName)

	require.False(t, missingOK)
}
