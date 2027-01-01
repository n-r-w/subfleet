//go:build integration

package lifecycle_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/archivescope"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	lifecyclerepo "github.com/n-r-w/subfleet/internal/repository/lifecycle"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// autoArchiveTestEnv bundles a real SQLite database and repositories for auto-archive integration tests.
type autoArchiveTestEnv struct {
	db      *sqlite.Service
	store   *lifecyclerepo.Service
	inspect *inspection.Service
	reg     *registration.Service
}

// newAutoArchiveTestEnv initializes a migrated SQLite database with lifecycle, inspection, and registration repos.
func newAutoArchiveTestEnv(t *testing.T) autoArchiveTestEnv {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	execRepo := executionrepo.New(db, nil)
	return autoArchiveTestEnv{
		db:      db,
		store:   lifecyclerepo.New(db, execRepo),
		inspect: inspection.New(db.Reader),
		reg:     registration.New(db),
	}
}

// execSeed runs a single SQL statement inside a writer transaction.
func (e autoArchiveTestEnv) execSeed(t *testing.T, sqlText string, args ...any) {
	t.Helper()
	err := e.db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(t.Context(), sqlText, args...)
		return execErr
	})
	require.NoError(t, err)
}

// latestActivityByID reads the UI-facing LatestActivityAt timestamp for a visible root.
func (e autoArchiveTestEnv) latestActivityByID(t *testing.T, id string) time.Time {
	t.Helper()
	nav, err := e.inspect.ListTaskRows(t.Context(), nil)
	require.NoError(t, err)
	for i := range nav.Tasks {
		if nav.Tasks[i].ID == id {
			return nav.Tasks[i].LatestActivityAt
		}
	}
	t.Fatalf("root %q not found in navigation", id)
	return time.Time{}
}

// TestAutoArchiveSelectionAndEligibility checks candidate filtering across managed, external, and standalone roots.
func TestAutoArchiveSelectionAndEligibility(t *testing.T) {
	t.Parallel()
	// Arrange roots isolating every timestamp source, active-work kind, boundary, and stale owned workflow.
	env := newAutoArchiveTestEnv(t)
	ctx := t.Context()
	const (
		cutoffMS = int64(1_700_000_000_000)
		oldMS    = cutoffMS - 1
		recentMS = cutoffMS + 1000
	)
	env.execSeed(t, `
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd,managed_epoch) VALUES
 ('chat-old','tok-chat-old',?1,'/work','/work',1),
 ('chat-exact','tok-chat-exact',?2,'/work','/work',1),
 ('chat-recent-zero-act','tok-chat-zero',?1,'/work','/work',1),
 ('chat-recent-queued','tok-chat-queued',?1,'/work','/work',1),
 ('chat-stale-run','tok-chat-stale-run',?1,'/work','/work',1),
 ('chat-recent-run','tok-chat-recent-run',?1,'/work','/work',1),
 ('chat-working','tok-chat-working',?1,'/work','/work',1),
 ('chat-active-sub','tok-chat-sub',?1,'/work','/work',1),
 ('chat-reserved-sub','tok-chat-res',?1,'/work','/work',1),
 ('chat-archived','tok-chat-archived',?1,'/work','/work',1),
 ('ext-old','tok-ext-old',?1,'/work','/work',NULL),
 ('ext-recent-event','tok-ext-ev',?1,'/work','/work',NULL),
 ('ext-recent-nested','tok-ext-nest',?1,'/work','/work',NULL),
 ('ext-active-sub','tok-ext-sub',?1,'/work','/work',NULL);
UPDATE orchestrators SET archived_at_ms=?1 WHERE id='chat-archived';
INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES
 ('chat-old','coding','Old chat'),
 ('chat-exact','coding','Boundary chat'),
 ('chat-recent-zero-act','coding','Migrated chat'),
 ('chat-recent-queued','coding','Queued chat'),
 ('chat-stale-run','coding','Stale owned run chat'),
 ('chat-recent-run','coding','Recent owned run chat'),
 ('chat-working','coding','Running chat'),
 ('chat-active-sub','coding','Chat with active child'),
 ('chat-reserved-sub','coding','Chat with reserved child'),
 ('chat-archived','coding','Already archived');
INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES
 ('chat-old','{}',1,1,'released'),
 ('chat-exact','{}',1,1,'released'),
 ('chat-recent-zero-act','{}',1,1,'released'),
 ('chat-recent-queued','{}',1,1,'released'),
 ('chat-stale-run','{}',1,1,'released'),
 ('chat-recent-run','{}',1,1,'released'),
 ('chat-working','{}',1,1,'working'),
 ('chat-active-sub','{}',1,1,'released'),
 ('chat-reserved-sub','{}',1,1,'released'),
 ('chat-archived','{}',1,1,'released');
INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('chat-old',1,'acknowledged','completed'),
 ('chat-exact',1,'acknowledged','completed'),
 ('chat-recent-zero-act',1,'acknowledged','completed'),
 ('chat-recent-queued',1,'acknowledged','completed'),
 ('chat-stale-run',1,'acknowledged','completed'),
 ('chat-recent-run',1,'acknowledged','completed'),
 ('chat-working',1,'acknowledged',NULL),
 ('chat-active-sub',1,'acknowledged','completed'),
 ('chat-reserved-sub',1,'acknowledged','completed'),
 ('chat-archived',1,'acknowledged','completed');
INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES
 (1,'chat-recent-zero-act',1,'text','e1','recent reply'),
 (2,'chat-recent-zero-act',1,'ordinary_posted','e2','migrated marker');
INSERT INTO session_activity(task_id,caller_id,created_at_ms,managed_event,visibility) VALUES
 ('chat-recent-zero-act','chat-recent-zero-act',?3,1,0),
 ('chat-recent-zero-act','chat-recent-zero-act',0,2,0);
INSERT INTO managed_messages(owner,id,revision,body,pending,images,binding,accepted_at_ms) VALUES
 ('chat-recent-queued',1,1,'queued while held',1,'[]','{}',?3);
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,launch_settings_json,driver_launch_json) VALUES
 ('sf-ext-old','ext-old','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
  'Done','suspended','completed',1,1,'h','1',?1,?1,?1,'{}','{}'),
 ('sf-ext-ev','ext-recent-event','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
  'Event fresh','suspended','completed',1,1,'h','1',?1,?1,?1,'{}','{}'),
 ('sf-ext-parent','ext-recent-nested','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
  'Parent','suspended','completed',1,1,'h','1',?1,?1,?1,'{}','{}'),
 ('sf-ext-active','ext-active-sub','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
  'Running','running',NULL,1,1,'h','1',?1,?1,?1,'{}','{}'),
 ('sf-chat-active','chat-active-sub','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
  'Running','running',NULL,1,1,'h','1',?1,?1,?1,'{}','{}');
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,parent_session_id,cwd,physical_cwd) VALUES
 ('child-orch','tok-child',?1,'sf-ext-parent','/work','/work');
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,launch_settings_json,driver_launch_json) VALUES
 ('sf-nested-fresh','child-orch','sf-1','worker','pi','pi_rpc','worker','/work','/work',
  'Nested fresh','suspended','completed',1,1,'h','1',?1,?3,?3,'{}','{}');
INSERT INTO session_events(session_id,seq,prompt_number,kind,payload_json,created_at_ms) VALUES
 ('sf-ext-ev',1,1,'turn_finished','{}',?3);
INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('ext-recent-event','ext-recent-event','sf-ext-ev',1);
INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase) VALUES
 ('sf-ext-old',1,1,?4),
 ('sf-ext-ev',1,1,?4),
 ('sf-ext-parent',1,1,?4),
 ('sf-nested-fresh',1,1,?4),
 ('sf-ext-active',1,1,?4),
 ('sf-chat-active',1,1,?5);
INSERT INTO launch_reservations(id,owner,name,physical_cwd) VALUES
 ('res-1','chat-reserved-sub','worker','/work');
INSERT INTO workflow_runs(id,workflow_id,orchestrator_id,initiator,cwd,physical_cwd,definition_json,
 route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms) VALUES
 ('run-owned-stale','review','chat-stale-run','orchestrator','/work','/work','{}','[]','{}','plan',1,'active',?1,?1),
 ('run-owned-fresh','review','chat-recent-run','orchestrator','/work','/work','{}','[]','{}','plan',1,'active',?1,?3),
 ('run-old-active','review',NULL,'orchestrator','/work','/work','{}','[]','{}','plan',1,'active',?1,?1),
 ('run-old-exited','review',NULL,'orchestrator','/work','/work','{}','[]','{}','plan',1,'exited',?1,?1),
 ('run-recent','review',NULL,'orchestrator','/work','/work','{}','[]','{}','plan',1,'active',?3,?3);
`, oldMS, cutoffMS, recentMS, string(execution.Acknowledged), string(execution.Preparing))

	// Act by querying candidate IDs before cutoffMS.
	candidates, err := env.store.InactiveRootIDs(ctx, cutoffMS)

	// Assert every isolated fresh timestamp source stays excluded while strictly older roots are selected.
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		"chat-active-sub",
		"chat-old",
		"chat-reserved-sub",
		"chat-stale-run",
		"chat-working",
		"ext-active-sub",
		"ext-old",
		"run-old-active",
		"run-old-exited",
	}, candidates)

	// Act by attempting admission on each candidate, plus fresh roots directly to verify writer parity.
	for _, fresh := range []string{
		"chat-exact",
		"chat-recent-zero-act",
		"chat-recent-queued",
		"chat-recent-run",
		"ext-recent-event",
		"ext-recent-nested",
		"run-recent",
	} {
		admitted, admitErr := uc.AdmitAutoArchive(ctx, env.store, fresh, cutoffMS)
		require.NoError(t, admitErr, "fresh root %s", fresh)
		require.Empty(t, admitted.IDs, "fresh root %s must be skipped on writer", fresh)
	}

	var admittedIDs []string
	for _, id := range candidates {
		admitted, admitErr := uc.AdmitAutoArchive(ctx, env.store, id, cutoffMS)
		require.NoError(t, admitErr, "candidate %s", id)
		if len(admitted.IDs) == 0 {
			continue
		}
		committed, finErr := uc.FinalizeArchive(ctx, env.store, admitted)
		require.NoError(t, finErr, "finalize %s", id)
		admittedIDs = append(admittedIDs, committed...)
	}

	// Assert idle roots (including stale owned/standalone runs) archive while active/reserved work is skipped cleanly.
	require.ElementsMatch(
		t,
		[]string{"chat-old", "chat-stale-run", "ext-old", "run-old-active", "run-old-exited"},
		admittedIDs,
	)
	for _, skipped := range []string{"chat-working", "chat-active-sub", "chat-reserved-sub", "ext-active-sub"} {
		err = env.db.Transact(ctx, func(tx *sql.Tx) error {
			return taskroot.CheckGuard(ctx, tx, skipped)
		})
		require.NoError(t, err, "skipped root %s must not retain a guard", skipped)
	}
}

// TestAutoArchiveRestoreGraceWindowAndActivityPreservation verifies single, project, and external restore windows.
func TestAutoArchiveRestoreGraceWindowAndActivityPreservation(t *testing.T) {
	t.Parallel()
	// Arrange archived managed chats (for single and selective project restore), a standalone run, and an external root.
	env := newAutoArchiveTestEnv(t)
	ctx := t.Context()
	const oldMS = int64(1_700_000_000_000)
	token := "sfo_external_restore_probe"
	digest := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(digest[:])
	projectKey := projectid.Key("", "/work")

	env.execSeed(t, `
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd,managed_epoch,archived_at_ms) VALUES
 ('chat-1','tok-chat-1',?1,'/work','/work',1,?1),
 ('chat-proj-selected','tok-chat-2',?1,'/work','/work',1,?1),
 ('chat-proj-untouched','tok-chat-3',?1,'/work','/work',1,?1),
 ('ext-1',?2,?1,'/work','/work',NULL,?1);
INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES
 ('chat-1','coding','Old chat'),
 ('chat-proj-selected','coding','Batch restored chat'),
 ('chat-proj-untouched','coding','Still archived sibling');
INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES
 ('chat-1','{}',1,1,'released'),
 ('chat-proj-selected','{}',1,1,'released'),
 ('chat-proj-untouched','{}',1,1,'released');
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,launch_settings_json,driver_launch_json) VALUES
 ('sf-ext-1','ext-1','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
  'Done','suspended','completed',1,1,'h','1',?1,?1,?1,'{}','{}');
INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,archived_at_ms) VALUES
 ('run-1','review','orchestrator','/work','/work','{}','[]','{}','plan',1,'exited',?1,?1,?1);
`, oldMS, tokenHash)

	beforeRestore := time.Now().UnixMilli()

	// Act by restoring one chat, one standalone run, one selected project sibling, and reviving the external session.
	restoredChat, err := env.store.Restore(ctx, uc.Selection{
		Task:             "chat-1",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"chat-1"}, restoredChat)

	restoredProject, err := env.store.Restore(ctx, uc.Selection{
		Task:             "",
		Project:          projectKey,
		RestoringIDs:     mo.Some([]string{"chat-proj-selected"}),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"chat-proj-selected"}, restoredProject)

	restoredRun, err := env.store.Restore(ctx, uc.Selection{
		Task:             "run-1",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"run-1"}, restoredRun)

	verified, err := env.reg.VerifyRegistration(ctx, tokenHash, mo.None[string]())
	require.NoError(t, err)
	require.Equal(t, mo.Some("ext-1"), verified.RestoredRoot)

	// Assert displayed LatestActivityAt stays at oldMS, untouched sibling stays archived, and restored roots survive.
	wantOldTime := time.UnixMilli(oldMS).UTC()
	for _, id := range []string{"chat-1", "chat-proj-selected", "run-1", "ext-1"} {
		require.Equal(t, wantOldTime, env.latestActivityByID(t, id))
	}
	var untouchedArchived, untouchedRestored sql.NullInt64
	err = env.db.Reader.QueryRowContext(
		ctx,
		`SELECT archived_at_ms, restored_at_ms FROM orchestrators WHERE id='chat-proj-untouched'`,
	).Scan(&untouchedArchived, &untouchedRestored)
	require.NoError(t, err)
	require.True(t, untouchedArchived.Valid)
	require.False(t, untouchedRestored.Valid)

	candidates, err := env.store.InactiveRootIDs(ctx, beforeRestore)
	require.NoError(t, err)
	require.Empty(t, candidates)

	// Act with a cutoff strictly after the recorded restore timestamps.
	futureCutoff := time.Now().Add(time.Minute).UnixMilli()
	candidates, err = env.store.InactiveRootIDs(ctx, futureCutoff)

	// Assert all restored roots become eligible again once the fresh restore window expires.
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"chat-1", "chat-proj-selected", "ext-1", "run-1"}, candidates)

	// Act by archiving chat-1 again and verifying restored_at_ms is cleared on archive.
	admitted, err := uc.AdmitAutoArchive(ctx, env.store, "chat-1", futureCutoff)
	require.NoError(t, err)
	require.Equal(t, []string{"chat-1"}, admitted.IDs)
	committed, err := uc.FinalizeArchive(ctx, env.store, admitted)
	require.NoError(t, err)
	require.Equal(t, []string{"chat-1"}, committed)

	var restoredAt sql.NullInt64
	err = env.db.Reader.QueryRowContext(ctx, `SELECT restored_at_ms FROM orchestrators WHERE id='chat-1'`).
		Scan(&restoredAt)
	require.NoError(t, err)
	require.False(t, restoredAt.Valid)
}

// TestAutoArchiveSkipsGuardedStoppingAndUpdatedRoots verifies writer-phase TOCTOU and guard safety after scanning.
func TestAutoArchiveSkipsGuardedStoppingAndUpdatedRoots(t *testing.T) {
	t.Parallel()
	// Arrange four old idle chats covering concurrent guard, active Stop, post-scan activity, and post-scan queue input.
	env := newAutoArchiveTestEnv(t)
	ctx := t.Context()
	const (
		cutoffMS = int64(1_700_000_000_000)
		oldMS    = cutoffMS - 10_000
	)
	env.execSeed(t, `
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd,managed_epoch) VALUES
 ('chat-guarded','tok-g',?1,'/work','/work',1),
 ('chat-stopping','tok-s',?1,'/work','/work',1),
 ('chat-updated','tok-u',?1,'/work','/work',1),
 ('chat-queued','tok-q',?1,'/work','/work',1);
INSERT INTO managed_chats(orchestrator_id,configuration) VALUES
 ('chat-guarded','coding'),('chat-stopping','coding'),('chat-updated','coding'),('chat-queued','coding');
INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES
 ('chat-guarded','{}',1,1,'released'),
 ('chat-stopping','{}',1,1,'released'),
 ('chat-updated','{}',1,1,'released'),
 ('chat-queued','{}',1,1,'released');
INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('chat-guarded',1,'acknowledged','completed'),
 ('chat-stopping',1,'acknowledged','completed'),
 ('chat-updated',1,'acknowledged','completed'),
 ('chat-queued',1,'acknowledged','completed');
INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition) VALUES
 ('op-stop','stop','chat-stopping','d','chat-stopping',1,1,'stopping');
`, oldMS)

	// Act by scanning candidates first, then mutating state concurrently before writer admission.
	scanned, err := env.store.InactiveRootIDs(ctx, cutoffMS)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"chat-guarded", "chat-queued", "chat-stopping", "chat-updated"}, scanned)

	err = env.db.Transact(ctx, func(tx *sql.Tx) error {
		return taskroot.Guard(ctx, tx, "chat-guarded")
	})
	require.NoError(t, err)
	env.execSeed(t, `
INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES (10,'chat-updated',1,'text','m1','fresh');
INSERT INTO session_activity(task_id,caller_id,created_at_ms,managed_event,visibility)
 VALUES ('chat-updated','chat-updated',?1,10,0);
INSERT INTO managed_messages(owner,id,revision,body,pending,images,binding,accepted_at_ms)
 VALUES ('chat-queued',1,1,'fresh queue',1,'[]','{}',?1);
`, cutoffMS+5000)

	// Act by trying to admit each previously scanned candidate.
	for _, id := range scanned {
		admitted, admitErr := uc.AdmitAutoArchive(ctx, env.store, id, cutoffMS)
		require.NoError(t, admitErr, "root %s", id)
		require.Empty(t, admitted.IDs, "root %s must be skipped", id)
	}

	// Assert chat-guarded kept its existing guard while skipped roots left no guard behind.
	err = env.db.Transact(ctx, func(tx *sql.Tx) error {
		return taskroot.CheckGuard(ctx, tx, "chat-guarded")
	})
	require.Error(t, err)
	for _, id := range []string{"chat-stopping", "chat-updated", "chat-queued"} {
		err = env.db.Transact(ctx, func(tx *sql.Tx) error {
			return taskroot.CheckGuard(ctx, tx, id)
		})
		require.NoError(t, err, "root %s must not keep a guard", id)
	}
}

// TestAutoArchiveInvalidatesScopedEmptyArchiveFingerprint verifies that a background auto-archive
// inside an active project group changes that group's archived set and rejects a stale EmptyArchive confirmation.
func TestAutoArchiveInvalidatesScopedEmptyArchiveFingerprint(t *testing.T) {
	t.Parallel()
	// Arrange a grouped project with one already-archived chat and one stale active chat eligible for auto-archive.
	ctx := t.Context()
	env := newAutoArchiveTestEnv(t)
	nowMS := time.Now().UnixMilli()
	oldMS := nowMS - 45*24*time.Hour.Milliseconds()
	cutoffMS := nowMS - 30*24*time.Hour.Milliseconds()
	projectKey := projectid.Key("", "/grouped-auto")
	env.execSeed(t, `
INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms)
 VALUES (?1,'grouped-auto','/grouped-auto',1,1,1);
INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES ('grp_work','Work',1,1);
INSERT INTO project_group_memberships(project_key,group_id,created_at_ms) VALUES (?1,'grp_work',1);
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd,git_common_dir,
 archived_at_ms,managed_epoch) VALUES
 ('chat-archived','tok-1',?2,'/grouped-auto','/grouped-auto','',?2,1),
 ('chat-stale','tok-2',?2,'/grouped-auto','/grouped-auto','',NULL,1);
INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES
 ('chat-archived','Review','Already archived'),
 ('chat-stale','Review','Stale active chat');
INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES
 ('chat-archived','{}',1,1,'released'),
 ('chat-stale','{}',1,1,'released');
INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('chat-archived',1,'acknowledged','completed'),
 ('chat-stale',1,'acknowledged','completed');
`, projectKey, oldMS)

	workFilter := projectgroup.Filter{
		GroupIDs:         []string{"grp_work"},
		IncludeUngrouped: false,
	}
	staleFingerprint := archivescope.Fingerprint([]string{"chat-archived"})

	// Act by auto-archiving chat-stale, then attempting scoped EmptyArchive with the pre-auto-archive fingerprint.
	admittedAuto, err := uc.AdmitAutoArchive(ctx, env.store, "chat-stale", cutoffMS)
	require.NoError(t, err)
	require.Equal(t, []string{"chat-stale"}, admittedAuto.IDs)
	archivedIDs, err := uc.FinalizeArchive(ctx, env.store, admittedAuto)
	require.NoError(t, err)
	require.Equal(t, []string{"chat-stale"}, archivedIDs)

	_, err = uc.AdmitDelete(ctx, env.store, uc.Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           workFilter,
		ScopeFingerprint: mo.Some(staleFingerprint),
	}, true, false, false)

	// Assert the stale confirmation is rejected before guard acquisition.
	require.ErrorIs(t, err, uc.ErrArchiveScopeChanged)

	// Act by retrying scoped EmptyArchive with the refreshed post-auto-archive fingerprint.
	refreshedFingerprint := archivescope.Fingerprint([]string{"chat-archived", "chat-stale"})
	admittedDelete, err := uc.AdmitDelete(ctx, env.store, uc.Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           workFilter,
		ScopeFingerprint: mo.Some(refreshedFingerprint),
	}, true, false, false)

	// Assert both archived roots are admitted cleanly and release guards.
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"chat-archived", "chat-stale"}, admittedDelete.IDs)
	require.NoError(t, env.store.Abort(ctx, admittedDelete))

	// Act by verifying global (All groups) EmptyArchive also rejects a stale snapshot after auto-archive.
	_, err = uc.AdmitDelete(ctx, env.store, uc.Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.Some(staleFingerprint),
	}, true, false, false)

	// Assert global stale fingerprint is rejected before guard acquisition.
	require.ErrorIs(t, err, uc.ErrArchiveScopeChanged)

	// Act by retrying global EmptyArchive with the refreshed snapshot fingerprint.
	admittedGlobal, err := uc.AdmitDelete(ctx, env.store, uc.Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.Some(refreshedFingerprint),
	}, true, false, false)

	// Assert global refreshed confirmation admits both archived roots cleanly.
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"chat-archived", "chat-stale"}, admittedGlobal.IDs)
	require.NoError(t, env.store.Abort(ctx, admittedGlobal))
}
