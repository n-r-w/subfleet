//go:build !integration

package operator

import (
	"context"
	"errors"
	"io"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestSnapshotKeepsItsOpeningBoundary ensures later pages cannot include new commits.
func TestSnapshotKeepsItsOpeningBoundary(t *testing.T) {
	t.Parallel()
	// Arrange a snapshot with more than one page and a later event that would be visible without the upper bound.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	svc := New(repo, nil, nil, nil, nil)
	first := make([]state.HistoryEvent, historyPageSize)
	for i := range first {
		first[i] = historyEvent(int64(i + 1))
	}
	const upper = historyPageSize + 1
	last := historyEvent(upper)
	gomock.InOrder(
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-1", Scope{}).Return(mo.Some(int64(upper)), nil),
		repo.EXPECT().
			ReadEventPage(gomock.Any(), EventQuery{
				ID:    "sf-1",
				After: 0,
				Upper: upper,
				Limit: historyPageSize,
			}).
			Return(first, nil),
		repo.EXPECT().ReadEventPage(gomock.Any(), EventQuery{
			ID:    "sf-1",
			After: historyPageSize,
			Upper: upper,
			Limit: historyPageSize,
		}).Return([]state.HistoryEvent{last}, nil),
	)
	stream, err := svc.OpenHistory(t.Context(), requestHistory(false))
	require.NoError(t, err)
	defer stream.Close()

	// Act by draining the full bounded history.
	var seen []int64
	for {
		event, err := stream.Next(t.Context())
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		seen = append(seen, event.Seq)
	}

	// Assert every visible sequence appears once and the reader ends exactly at the original boundary.
	require.Len(t, seen, upper)
	for i, seq := range seen {
		require.EqualValues(t, i+1, seq)
	}
}

// TestLiveHistoryRereadsAfterCommitRaces verifies a wake received during an empty read is not lost.
func TestLiveHistoryRereadsAfterCommitRaces(t *testing.T) {
	t.Parallel()
	// Arrange one replay record and two more committed when the live reader first reaches its tail.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	svc := New(repo, source, nil, nil, nil)
	wake := make(chan struct{}, 1)
	released := make(chan struct{})
	cursor := EventQuery{
		ID:    "sf-1",
		After: 1,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}
	replayed := historyEvent(2)
	third := historyEvent(3)
	fourth := historyEvent(4)
	replay := repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]state.HistoryEvent{replayed}, nil)
	cursor.After = 2
	gomock.InOrder(
		source.EXPECT().SubscribeHistory("sf-1").Return((<-chan struct{})(wake), func() { close(released) }),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-1", Scope{}).Return(mo.Some(int64(2)), nil),
		replay,
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).
			DoAndReturn(func(context.Context, EventQuery) ([]state.HistoryEvent, error) {
				wake <- struct{}{}
				return nil, nil
			}),
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]state.HistoryEvent{third, fourth}, nil),
	)
	request := requestHistory(true)
	request.After = 1
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := svc.OpenHistory(ctx, request)
	require.NoError(t, err)

	// Act by reading replay followed by live rows after the concurrent wakeup.
	var seen []state.HistoryEvent
	for range 3 {
		event, err := stream.Next(ctx)
		require.NoError(t, err)
		seen = append(seen, event)
	}
	stream.Close()

	// Assert order, exclusive resume and release of the source registration.
	require.Equal(t, []state.HistoryEvent{replayed, third, fourth}, seen)
	requireClosed(t, released)
}

// TestLiveHistoryRechecksBoundCaller verifies policy invalidation wakes an idle stream and does not apply fallback.
func TestLiveHistoryRechecksBoundCaller(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a selected caller whose policy disappears when the reader is at the live tail.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionQueryRepository(ctrl)
		source := NewMockSessionSource(ctrl)
		policy := NewMockCallerPolicy(ctrl)
		svc := New(repo, source, nil, policy, nil)
		wake := make(chan struct{})
		gone := errors.New("test caller removed")
		gomock.InOrder(
			policy.EXPECT().ResolveSessionCaller("requested").Return("bound", true, nil),
			source.EXPECT().SubscribeHistory("sf-1").Return((<-chan struct{})(wake), func() {}),
			repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-1", Scope{}).Return(mo.Some(int64(4)), nil),
			repo.EXPECT().ReadEventPage(gomock.Any(), gomock.Any()).Return(nil, nil),
			policy.EXPECT().CanViewAllSessions("bound").Return(false, gone),
		)
		request := requestHistory(true)
		request.Selection.Caller = mo.Some("requested")
		request.After = 4
		stream, err := svc.OpenHistory(t.Context(), request)
		require.NoError(t, err)
		defer stream.Close()
		result := make(chan error, 1)
		go func() { _, nextErr := stream.Next(t.Context()); result <- nextErr }()
		synctest.Wait()

		// Act by invalidating policy with no new session events.
		svc.PolicyChanged(func() {})
		synctest.Wait()

		// Assert the open stream rejects the old policy and retains the cause rather than resolving a new caller.
		select {
		case err := <-result:
			require.ErrorIs(t, err, controller.ErrCallerDenied)
			require.ErrorIs(t, err, gone)
		default:
			t.Fatal("policy invalidation did not wake the reader")
		}
	})
}

// TestLiveHistoryDeniesBufferedReplayAfterScopeNarrows checks denial before delivery of the next buffered record.
func TestLiveHistoryDeniesBufferedReplayAfterScopeNarrows(t *testing.T) {
	t.Parallel()
	// Arrange two committed records for a session visible only with the bound caller's broad permission.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	policy := NewMockCallerPolicy(ctrl)
	svc := New(repo, source, nil, policy, nil)
	first, second := historyEvent(1), historyEvent(2)
	cursor := EventQuery{
		ID:    first.SessionID,
		After: 0,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}
	gomock.InOrder(
		policy.EXPECT().ResolveSessionCaller("requested").Return("bound", true, nil),
		source.EXPECT().SubscribeHistory(first.SessionID).Return(make(<-chan struct{}), func() {}),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), first.SessionID, Scope{}).Return(mo.Some(second.Seq), nil),
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]state.HistoryEvent{first, second}, nil),
		policy.EXPECT().CanViewAllSessions("bound").Return(false, nil),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), first.SessionID, Scope{
			Root:         mo.None[string](),
			Caller:       mo.Some("bound"),
			GitCommonDir: mo.None[string](),
		}).Return(mo.None[int64](), nil),
	)
	request := requestHistory(true)
	request.Selection.Caller = mo.Some("requested")
	stream, err := svc.OpenHistory(t.Context(), request)
	require.NoError(t, err)
	defer stream.Close()
	got, err := stream.Next(t.Context())
	require.NoError(t, err)
	require.Equal(t, first, got)

	// Act by invalidating policy between deliveries from the same page.
	svc.PolicyChanged(func() {})
	got, err = stream.Next(t.Context())

	// Assert the scoped lookup denies access before the buffered record is returned.
	require.ErrorIs(t, err, controller.ErrUnknownSession)
	require.Zero(t, got)
}

// TestOpenHistoryRejectsInvalidGitCommonDir checks relative and empty GitCommonDir rejection.
func TestOpenHistoryRejectsInvalidGitCommonDir(t *testing.T) {
	t.Parallel()
	// Arrange an operator service with mocked dependencies.
	ctrl := gomock.NewController(t)
	svc := New(
		NewMockSessionQueryRepository(ctrl),
		NewMockSessionSource(ctrl),
		NewMockProjectDirResolver(ctrl),
		NewMockCallerPolicy(ctrl),
		nil,
	)

	// Act and assert relative and empty Git common directories fail with ErrInvalidProject.
	for _, bad := range []string{"", "relative/git"} {
		request := requestHistory(false)
		request.Selection.GitCommonDir = mo.Some(bad)
		stream, err := svc.OpenHistory(t.Context(), request)
		require.Nil(t, stream)
		require.ErrorIs(t, err, controller.ErrInvalidProject)
	}
}

// TestLiveHistoryPreservesGitCommonDirAcrossPolicyReload checks bindScope keeps GitCommonDir after PolicyChanged.
func TestLiveHistoryPreservesGitCommonDirAcrossPolicyReload(t *testing.T) {
	t.Parallel()
	// Arrange a live stream opened with a GitCommonDir and a caller whose policy narrows on reload.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	policy := NewMockCallerPolicy(ctrl)
	svc := New(repo, source, nil, policy, nil)
	first, second := historyEvent(1), historyEvent(2)
	cursor := EventQuery{
		ID:    first.SessionID,
		After: 0,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}
	gitDir := mo.Some("/repo/.git")
	gomock.InOrder(
		policy.EXPECT().ResolveSessionCaller("requested").Return("bound", true, nil),
		source.EXPECT().SubscribeHistory(first.SessionID).Return(make(<-chan struct{}), func() {}),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), first.SessionID, Scope{
			Root:         mo.None[string](),
			GitCommonDir: gitDir,
			Caller:       mo.None[string](),
		}).Return(mo.Some(second.Seq), nil),
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]state.HistoryEvent{first, second}, nil),
		policy.EXPECT().CanViewAllSessions("bound").Return(false, nil),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), first.SessionID, Scope{
			Root:         mo.None[string](),
			GitCommonDir: gitDir,
			Caller:       mo.Some("bound"),
		}).Return(mo.Some(second.Seq), nil),
	)
	request := requestHistory(true)
	request.Selection.Caller = mo.Some("requested")
	request.Selection.GitCommonDir = gitDir
	stream, err := svc.OpenHistory(t.Context(), request)
	require.NoError(t, err)
	defer stream.Close()
	got, err := stream.Next(t.Context())
	require.NoError(t, err)
	require.Equal(t, first, got)

	// Act by reloading policy and reading the next buffered event.
	svc.PolicyChanged(func() {})
	got, err = stream.Next(t.Context())

	// Assert the recheck preserved GitCommonDir alongside the narrowed caller and delivered the event.
	require.NoError(t, err)
	require.Equal(t, second, got)
}

// requestHistory returns a request scoped to the test's global session ID.
func requestHistory(live bool) controller.HistoryRequest {
	return controller.HistoryRequest{
		Selection: controller.SessionSelection{},
		ID:        "sf-1",
		After:     0,
		Live:      live,
	}
}

// historyEvent constructs a record at the specified committed sequence.
func historyEvent(seq int64) state.HistoryEvent {
	return state.HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         state.Output,
		CreatedAt:    time.Time{},
		Facts:        state.HistoryFacts{},
	}
}

// requireClosed verifies cleanup was synchronous with closing the history reader.
func requireClosed(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	default:
		t.Fatal("history subscription was not released")
	}
}
