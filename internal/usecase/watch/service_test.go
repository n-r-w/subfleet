//go:build !integration

package watch

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	watchctrl "github.com/n-r-w/subfleet/internal/controller/watch"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestServiceOpenResolvesScopeAndHandlesCancellation verifies scope resolution and startup cancellation.
func TestServiceOpenResolvesScopeAndHandlesCancellation(t *testing.T) {
	t.Parallel()

	t.Run("resolves scope and opens client", func(t *testing.T) {
		t.Parallel()
		// Arrange mocked scope resolver and opener returning a session client.
		ctrl := gomock.NewController(t)
		dirs := NewMockScopeResolver(ctrl)
		opener := NewMockClientOpener(ctrl)
		client := NewMockOperatorClient(ctrl)
		gitDir := mo.Some("/repo/.git")
		dirs.EXPECT().ResolveScope(gomock.Any(), "/work").Return(Scope{
			PhysicalCWD:  "/real/work",
			GitCommonDir: gitDir,
		}, nil)
		opener.EXPECT().Open("/real/work", gitDir).Return(client, nil)

		// Act by opening the watch session.
		svc := New(dirs, opener)
		session, err := svc.Open(t.Context(), "/work")

		// Assert the session reports the resolved physical CWD.
		require.NoError(t, err)
		require.Equal(t, "/real/work", session.PhysicalCWD())
	})

	t.Run("returns ErrStartupCanceled when context cancels during Git discovery", func(t *testing.T) {
		t.Parallel()
		// Arrange a canceled context and a Git lookup error.
		ctrl := gomock.NewController(t)
		dirs := NewMockScopeResolver(ctrl)
		opener := NewMockClientOpener(ctrl)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		dirs.EXPECT().ResolveScope(ctx, "/work").Return(Scope{}, errors.New("git interrupted"))

		// Act by opening the watch session.
		svc := New(dirs, opener)
		session, err := svc.Open(ctx, "/work")

		// Assert startup cancellation is reported cleanly.
		require.ErrorIs(t, err, watchctrl.ErrStartupCanceled)
		require.Nil(t, session)
	})

	t.Run("propagates non-canceled Git discovery error", func(t *testing.T) {
		t.Parallel()
		// Arrange a live context with a Git lookup error.
		ctrl := gomock.NewController(t)
		dirs := NewMockScopeResolver(ctrl)
		opener := NewMockClientOpener(ctrl)
		gitErr := errors.New("broken git repo")
		dirs.EXPECT().ResolveScope(gomock.Any(), "/work").Return(Scope{}, gitErr)

		// Act by opening the watch session.
		svc := New(dirs, opener)
		session, err := svc.Open(t.Context(), "/work")

		// Assert the original Git error is preserved without masquerading as cancellation.
		require.ErrorIs(t, err, gitErr)
		require.NotErrorIs(t, err, watchctrl.ErrStartupCanceled)
		require.Nil(t, session)
	})
}

// TestScopedSessionMapsSnapshotsErrorsAndJournalCursors verifies DTO mapping, denials, and cursor resumption.
func TestScopedSessionMapsSnapshotsErrorsAndJournalCursors(t *testing.T) {
	t.Parallel()
	// Arrange a scoped session backed by a mocked OperatorClient.
	ctrl := gomock.NewController(t)
	dirs := NewMockScopeResolver(ctrl)
	opener := NewMockClientOpener(ctrl)
	client := NewMockOperatorClient(ctrl)
	dirs.EXPECT().ResolveScope(gomock.Any(), "/work").Return(Scope{
		PhysicalCWD:  "/work",
		GitCommonDir: mo.None[string](),
	}, nil)
	opener.EXPECT().Open("/work", mo.None[string]()).Return(client, nil)

	scoped, err := New(dirs, opener).Open(t.Context(), "/work")
	require.NoError(t, err)

	// Act and assert ListSessions maps fields.
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	client.EXPECT().ListSessions(gomock.Any()).Return([]Session{{
		ID:             "sf-1",
		OrchestratorID: "orch-1",
		LocalSessionID: "sf-1",
		Initiator:      "host",
		Agent:          "coder",
		Backend:        "pi",
		BackendAgent:   mo.Some("sub"),
		Model:          mo.Some("m1"),
		Thinking:       mo.Some("high"),
		Description:    "task",
		CWD:            "/work",
		PhysicalCWD:    "/work",
		Status:         SessionRunning,
		Failure:        mo.None[Failure](),
		WriteFault: mo.Some(Failure{
			Code:           "storage_write_failed",
			Message:        "disk full",
			Uncertain:      true,
			MayHaveEffects: mo.Some(true),
		}),
		LastEventSeq: 4,
		CreatedAt:    now,
		UpdatedAt:    now,
	}}, nil)
	sessions, err := scoped.ListSessions(t.Context())
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Equal(t, viewdata.SessionRunning, sessions[0].Status)
	require.Equal(t, mo.Some("high"), sessions[0].Thinking)
	require.Equal(t, "disk full", sessions[0].WriteFault.MustGet().Message)

	// Act on a scoped rejection joined with a stream failure.
	denied := errors.Join(ErrScopeDenied, io.ErrUnexpectedEOF)
	client.EXPECT().ListRuns(gomock.Any()).Return(nil, denied)
	_, err = scoped.ListRuns(t.Context())
	// Assert the controller can classify denial without losing either cause.
	require.ErrorIs(t, err, watchctrl.ErrDenied)
	require.ErrorIs(t, err, ErrScopeDenied)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.EqualError(t, err, denied.Error())

	// Act and assert other errors retain their diagnostic without clearing cached data.
	client.EXPECT().ListErrors(gomock.Any()).Return(nil, errors.New("HTTP 500: boom"))
	_, err = scoped.ListErrors(t.Context())
	require.NotErrorIs(t, err, watchctrl.ErrDenied)
	require.Equal(t, "HTTP 500: boom", err.Error())

	// Act by subscribing to a journal, applying a batch, and verifying deferred mutation + cursor advancement.
	journal := scoped.OpenJournal("sf-1")
	sub1 := NewMockSubscription(ctrl)
	sub2 := NewMockSubscription(ctrl)
	client.EXPECT().Subscribe(gomock.Any(), "sf-1", int64(0)).Return(sub1)
	sub1.EXPECT().Receive().Return(Batch{
		Events:   []execution.HistoryEvent{testTextHistoryEvent(now, 7, "first answer")},
		Admitted: false,
		Err:      io.ErrUnexpectedEOF,
		Closed:   false,
	})
	sub1.EXPECT().Close()

	ctrlSub1 := journal.Subscribe(t.Context())
	batch1 := ctrlSub1.Receive()
	// Assert receiving does not mutate journal before Apply runs.
	require.Equal(t, int64(0), journal.Cursor())
	require.Empty(t, journal.Snapshot().Entries)
	require.NotNil(t, batch1.Apply)
	batch1.Apply()
	ctrlSub1.Close()

	require.Equal(t, int64(7), journal.Cursor())
	require.Len(t, journal.Snapshot().Entries, 1)
	require.Equal(t, "first answer", journal.Snapshot().Entries[0].Detail)

	// Act by re-subscribing and asserting the journal resumes from cursor 7 and deduplicates repeated seq 7.
	client.EXPECT().Subscribe(gomock.Any(), "sf-1", int64(7)).Return(sub2)
	sub2.EXPECT().Receive().Return(Batch{
		Events: []execution.HistoryEvent{
			testTextHistoryEvent(now, 7, "duplicate answer"),
			testTextHistoryEvent(now, 8, "second answer"),
		},
		Admitted: false,
		Err:      nil,
		Closed:   false,
	})
	sub2.EXPECT().Close()

	ctrlSub2 := journal.Subscribe(t.Context())
	batch2 := ctrlSub2.Receive()
	batch2.Apply()
	ctrlSub2.Close()

	require.Equal(t, int64(8), journal.Cursor())
	require.Len(t, journal.Snapshot().Entries, 2)
	require.Equal(t, "second answer", journal.Snapshot().Entries[1].Detail)
}

func testTextHistoryEvent(at time.Time, seq int64, text string) execution.HistoryEvent {
	return execution.HistoryEvent{
		CreatedAt:    at,
		Kind:         execution.Output,
		PromptNumber: 1,
		Seq:          seq,
		SessionID:    "sf-1",
		Facts: execution.HistoryFacts{
			ToolServer:       mo.None[string](),
			ToolOutput:       mo.None[string](),
			StoppedBy:        mo.None[string](),
			BackendID:        mo.None[string](),
			PaneScreen:       mo.None[string](),
			HandlerID:        mo.None[string](),
			InstalledVersion: mo.None[string](),
			ToolArgs:         nil,
			Detail:           mo.None[string](),
			Failure:          mo.None[execution.HistoryFailure](),
			Failed:           mo.None[bool](),
			OutputKind:       mo.Some(execution.Text),
			Outcome:          mo.None[execution.Outcome](),
			Prompt:           mo.None[string](),
			Response:         mo.None[string](),
			ToolSubject:      mo.None[string](),
			Text:             mo.Some(text),
			ToolName:         mo.None[string](),
			ToolCallID:       mo.None[string](),
			Workflow:         mo.None[workflow.Event](),
		},
	}
}
