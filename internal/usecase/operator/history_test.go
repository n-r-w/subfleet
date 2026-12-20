//go:build !integration

package operator

import (
	"context"
	"errors"
	"io"
	"math"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestSnapshotKeepsItsOpeningBoundary ensures later pages cannot include new commits.
func TestSnapshotKeepsItsOpeningBoundary(t *testing.T) {
	t.Parallel()
	// Arrange a snapshot with more than one page and a later event that would be visible without the upper bound.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	svc := New(repo, nil, nil, nil, nil, nil)
	first := make([]execution.HistoryEvent, historyPageSize)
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
		}).Return([]execution.HistoryEvent{last}, nil),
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
	svc := New(repo, source, nil, nil, nil, nil)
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
	replay := repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]execution.HistoryEvent{replayed}, nil)
	cursor.After = 2
	gomock.InOrder(
		source.EXPECT().SubscribeHistory("sf-1").Return((<-chan struct{})(wake), func() { close(released) }),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-1", Scope{}).Return(mo.Some(int64(2)), nil),
		replay,
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).
			DoAndReturn(func(context.Context, EventQuery) ([]execution.HistoryEvent, error) {
				wake <- struct{}{}
				return nil, nil
			}),
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]execution.HistoryEvent{third, fourth}, nil),
	)
	request := requestHistory(true)
	request.After = 1
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := svc.OpenHistory(ctx, request)
	require.NoError(t, err)

	// Act by reading replay followed by live rows after the concurrent wakeup.
	var seen []execution.HistoryEvent
	for range 3 {
		event, err := stream.Next(ctx)
		require.NoError(t, err)
		seen = append(seen, event)
	}
	stream.Close()

	// Assert order, exclusive resume and release of the source registration.
	require.Equal(t, []execution.HistoryEvent{replayed, third, fourth}, seen)
	requireClosed(t, released)
}

// TestLiveHistoryEndsOnDeletion verifies an empty page after a delete wake closes the subscription.
func TestLiveHistoryEndsOnDeletion(t *testing.T) {
	t.Parallel()
	// Arrange a session at the live tail and commit its deletion during the first empty read.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	svc := New(repo, source, nil, nil, nil, nil)
	wake := make(chan struct{}, 1)
	released := make(chan struct{})
	query := EventQuery{
		ID:    "sf-1",
		After: 0,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}
	gomock.InOrder(
		source.EXPECT().SubscribeHistory("sf-1").Return((<-chan struct{})(wake), func() { close(released) }),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-1", Scope{}).Return(mo.Some(int64(0)), nil),
		repo.EXPECT().ReadEventPage(gomock.Any(), query).
			DoAndReturn(func(context.Context, EventQuery) ([]execution.HistoryEvent, error) {
				wake <- struct{}{}
				return nil, nil
			}),
		repo.EXPECT().ReadEventPage(gomock.Any(), query).Return(nil, nil),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-1", Scope{}).Return(mo.None[int64](), nil),
	)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stream, err := svc.OpenHistory(ctx, requestHistory(true))
	require.NoError(t, err)
	defer stream.Close()

	// Act by waiting for the live tail.
	_, err = stream.Next(ctx)

	// Assert the stream ends normally and releases its subscription immediately.
	require.ErrorIs(t, err, io.EOF)
	requireClosed(t, released)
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
		nil, nil, nil,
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

// TestLiveHistoryMatchesInitiatorAndGitCommonDir checks scoped admission before replay.
func TestLiveHistoryMatchesInitiatorAndGitCommonDir(t *testing.T) {
	t.Parallel()
	// Arrange a live stream opened with an exact initiator and a Git directory.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	svc := New(repo, source, nil, nil, nil, nil)
	first, second := historyEvent(1), historyEvent(2)
	cursor := EventQuery{
		ID:    first.SessionID,
		After: 0,
		Upper: math.MaxInt64,
		Limit: historyPageSize,
	}
	gitDir := mo.Some("/repo/.git")
	gomock.InOrder(
		source.EXPECT().SubscribeHistory(first.SessionID).Return(make(<-chan struct{}), func() {}),
		repo.EXPECT().FindHistoryBoundary(gomock.Any(), first.SessionID, Scope{
			Root:         mo.None[string](),
			GitCommonDir: gitDir,
			Initiator:    mo.Some("requested"),
		}).Return(mo.Some(second.Seq), nil),
		repo.EXPECT().ReadEventPage(gomock.Any(), cursor).Return([]execution.HistoryEvent{first, second}, nil),
	)
	request := requestHistory(true)
	request.Selection.Initiator = mo.Some("requested")
	request.Selection.GitCommonDir = gitDir
	stream, err := svc.OpenHistory(t.Context(), request)
	require.NoError(t, err)
	defer stream.Close()
	got, err := stream.Next(t.Context())
	require.NoError(t, err)
	require.Equal(t, first, got)

	// Act by reading the next buffered event.
	got, err = stream.Next(t.Context())

	// Assert the stream returns the second record in the same scope.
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
func historyEvent(seq int64) execution.HistoryEvent {
	return execution.HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         execution.Output,
		CreatedAt:    time.Time{},
		Facts:        execution.HistoryFacts{},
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
