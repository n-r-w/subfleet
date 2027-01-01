//go:build !integration

package suggestions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/promptsuggestion"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// newChat supplies a project-scoped suggestion configuration and controlled backend.
func newChat(t *testing.T) (*Service, *MockHistorySource, *MockRunner) {
	t.Helper()
	ctrl := gomock.NewController(t)
	history := NewMockHistorySource(ctrl)
	prefs := NewMockSettingsReader(ctrl)
	runner := NewMockRunner(ctrl)
	global := settings.ResolveNamespace(promptsuggestion.NamespaceSpec(), settings.ScopeGlobal, mo.None[string](),
		map[string]settings.Value{promptsuggestion.FieldEnabled: settings.BoolValue(true)}, nil)
	prefs.EXPECT().Resolve(gomock.Any(), promptsuggestion.Namespace, mo.None[string]()).Return(global, nil).AnyTimes()
	project := mo.Some("project")
	resolved := settings.ResolveNamespace(promptsuggestion.NamespaceSpec(), settings.ScopeProject, project,
		map[string]settings.Value{promptsuggestion.FieldEnabled: settings.BoolValue(true)},
		map[string]settings.Value{promptsuggestion.FieldPrompt: settings.StringValue("project prompt")})
	prefs.EXPECT().Resolve(gomock.Any(), promptsuggestion.Namespace, project).Return(resolved, nil).AnyTimes()
	svc := New(history, prefs, runner)
	t.Cleanup(svc.Close)
	return svc, history, runner
}

// settled returns a failed managed attempt eligible for a follow-up.
func settled() History {
	return History{
		Title:         "Topic",
		ProjectKey:    "project",
		Cursor:        12,
		LatestTurnID:  1,
		LatestOutcome: mo.Some(execution.Failed),
		Turns:         []string{"failed"},
	}
}

// TestCompetingStarts preserves the initial seed when another chat wins during setup.
func TestCompetingStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange: stall the first session until another chat has started.
		svc, history, runner := newChat(t)
		history.EXPECT().SuggestionHistory(gomock.Any(), gomock.Any(), int64(0)).Return(settled(), nil).AnyTimes()
		release := make(chan struct{})
		var inputs []string
		session := Session{
			Generate: func(_ context.Context, input string) (string, error) {
				inputs = append(inputs, input)
				return "next", nil
			},
			Close: func() {},
		}
		runner.EXPECT().
			OpenSuggestion(gomock.Any(), gomock.Any()).
			DoAndReturn(func(context.Context, OpenRequest) (Session, error) {
				<-release
				return session, nil
			})
		runner.EXPECT().OpenSuggestion(gomock.Any(), gomock.Any()).Return(session, nil).AnyTimes()
		// Act
		svc.Request(t.Context(), "a")
		synctest.Wait()
		svc.Request(t.Context(), "b")
		synctest.Wait()
		close(release)
		synctest.Wait()
		// Assert
		require.Len(t, inputs, 1)
		// Act
		time.Sleep(10 * time.Second)
		svc.Request(t.Context(), "a")
		synctest.Wait()
		// Assert
		require.Len(t, inputs, 2)
		require.Contains(t, inputs[1], settled().Title)
	})
}

// TestGlobalSpacing checks that failure consumes a slot but abandoned demand never runs.
func TestGlobalSpacing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		svc, history, runner := newChat(t)
		history.EXPECT().SuggestionHistory(gomock.Any(), gomock.Any(), int64(0)).Return(settled(), nil).AnyTimes()
		calls := 0
		runner.EXPECT().OpenSuggestion(gomock.Any(), gomock.Any()).Return(Session{
			Generate: func(context.Context, string) (string, error) {
				calls++
				if calls == 1 {
					return "", errors.New("failed")
				}
				return "next", nil
			},
			Close: func() {},
		}, nil).AnyTimes()
		// Act: poll a different chat just before the default interval expires.
		svc.Request(t.Context(), "a")
		synctest.Wait()
		time.Sleep(9 * time.Second)
		svc.Request(t.Context(), "b")
		synctest.Wait()
		// Assert: no automatic retry without fresh demand.
		require.True(t, svc.Request(t.Context(), "b").Pending)
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, 1, calls)
		// Act
		svc.Request(t.Context(), "b")
		synctest.Wait()
		// Assert
		require.Equal(t, "next", svc.Request(t.Context(), "b").Suggestion)
	})
}

// TestSuggestionSession checks coalescing, lazy continuation and idle eviction.
func TestSuggestionSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two successive durable snapshots for the same project.
		released := 0
		svc, history, runner := newChat(t)
		first := settled()
		active := first
		active.LatestTurnID = 2
		active.LatestOutcome = mo.None[execution.Outcome]()
		active.Turns = nil
		second := first
		second.Cursor = 29
		second.LatestTurnID = 2
		second.Turns = []string{"next"}
		var inputs []string
		session := Session{
			Generate: func(_ context.Context, input string) (string, error) {
				inputs = append(inputs, input)
				return " retry ", nil
			},
			Close: func() { released++ },
		}
		gomock.InOrder(
			history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(first, nil),
			runner.EXPECT().
				OpenSuggestion(gomock.Any(), OpenRequest{
					Backend: "",
					Model:   "",
					Effort:  "",
					System:  "project prompt",
				}).
				Return(session, nil),
			history.EXPECT().SuggestionHistory(gomock.Any(), "chat", first.Cursor).Return(active, nil),
			history.EXPECT().SuggestionHistory(gomock.Any(), "chat", first.Cursor).Return(second, nil),
		)
		// Act and assert demand starts asynchronously and polls reuse the result.
		require.True(t, svc.Request(t.Context(), "chat").Pending)
		synctest.Wait()
		svc.Reset(mo.Some("other"))
		got := svc.Request(t.Context(), "chat")
		require.False(t, got.Pending)
		require.Equal(t, "retry", got.Suggestion)
		require.Equal(t, "1", got.TurnID)

		// Act with a poll overlapping a new turn.
		time.Sleep(10 * time.Second)
		svc.Invalidate("chat")
		require.True(t, svc.Request(t.Context(), "chat").Pending)
		synctest.Wait()
		// Assert settlement supersedes the empty result but keeps the prior prefix.
		svc.Invalidate("chat")
		require.True(t, svc.Request(t.Context(), "chat").Pending)
		synctest.Wait()
		require.Equal(t, "2", svc.Request(t.Context(), "chat").TurnID)
		require.Equal(t, []string{"Chat: Topic\n\nfailed", "Chat: Topic\n\nfailed\n\nnext"}, inputs)
		time.Sleep(idleTTL)
		synctest.Wait()
		require.Equal(t, 1, released)
	})
}

// TestRollover rereads a full seed only after a warm delta exceeds the budget.
func TestRollover(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a warm prefix followed by many newly settled turns.
		svc, history, runner := newChat(t)
		first := settled()
		delta := first
		delta.Turns = nil
		for range 10 {
			delta.Turns = append(delta.Turns, strings.Repeat("x", 7<<10))
		}
		delta.Cursor = 99
		delta.LatestTurnID = 11
		all := delta
		all.Title = "Updated"
		all.Turns = append(first.Turns, delta.Turns...)
		var inputs []string
		closed := 0
		session := Session{
			Generate: func(_ context.Context, input string) (string, error) {
				inputs = append(inputs, input)
				return "draft", nil
			},
			Close: func() { closed++ },
		}
		gomock.InOrder(
			history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(first, nil),
			runner.EXPECT().OpenSuggestion(gomock.Any(), gomock.Any()).Return(session, nil),
			history.EXPECT().SuggestionHistory(gomock.Any(), "chat", first.Cursor).Return(delta, nil),
			history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(all, nil),
			runner.EXPECT().OpenSuggestion(gomock.Any(), gomock.Any()).Return(session, nil),
		)
		// Act across the boundary.
		svc.Request(t.Context(), "chat")
		synctest.Wait()
		time.Sleep(10 * time.Second)
		svc.Invalidate("chat")
		svc.Request(t.Context(), "chat")
		synctest.Wait()
		// Assert the old conversation closed and a fresh bounded seed replaced it.
		require.Equal(t, 1, closed)
		require.Len(t, inputs, 2)
		require.Contains(t, inputs[1], "Updated")
		require.LessOrEqual(t, len(inputs[1]), lowWater)
		svc.Reset(mo.Some("project"))
		synctest.Wait()
		require.Equal(t, 2, closed)
	})
}

// TestSuggestionCancellation verifies superseded work cannot publish a late result.
func TestSuggestionCancellation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a backend returning after cancellation.
		svc, history, runner := newChat(t)
		history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(settled(), nil).Times(5)
		released := 0
		runner.EXPECT().OpenSuggestion(gomock.Any(), gomock.Any()).Return(Session{
			Generate: func(ctx context.Context, _ string) (string, error) { <-ctx.Done(); return "obsolete", nil },
			Close:    func() { released++ },
		}, nil).Times(5)
		// Act and assert lifecycle boundaries cancel a pending call.
		for i, cancel := range []func(){
			func() { svc.Reset(mo.Some("project")) },
			func() { svc.Reset(mo.None[string]()) },
			func() { svc.Invalidate("chat") },
			func() { svc.PurgeTasks(t.Context(), []string{"chat"}) },
			svc.Close,
		} {
			require.True(t, svc.Request(t.Context(), "chat").Pending)
			synctest.Wait()
			require.True(t, svc.Request(t.Context(), "chat").Pending)
			cancel()
			synctest.Wait()
			require.Equal(t, i+1, released)
			time.Sleep(10 * time.Second)
		}
	})
}

// TestUnsettledChat verifies an open attempt does not generate from the prior turn.
func TestUnsettledChat(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a pending latest attempt and an older filtered snapshot.
		svc, history, _ := newChat(t)
		h := settled()
		h.LatestTurnID++
		h.LatestOutcome = mo.None[execution.Outcome]()
		history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(h, nil)
		// Act through the asynchronous poll.
		svc.Request(t.Context(), "chat")
		synctest.Wait()
		result := svc.Request(t.Context(), "chat")
		// Assert no draft is published and polling stops.
		require.False(t, result.Pending)
		require.Empty(t, result.Suggestion)
		require.Empty(t, result.TurnID)
	})
}

// TestDisabledSuggestions verifies the default avoids loading conversation history.
func TestDisabledSuggestions(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange the global default without allowing history access.
		ctrl := gomock.NewController(t)
		prefs := NewMockSettingsReader(ctrl)
		prefs.EXPECT().
			Resolve(gomock.Any(), promptsuggestion.Namespace, mo.None[string]()).
			Return(settings.ResolvedNamespace{}, nil)
		svc := New(NewMockHistorySource(ctrl), prefs, NewMockRunner(ctrl))
		t.Cleanup(svc.Close)
		// Act on fresh demand.
		svc.Request(t.Context(), "chat")
		synctest.Wait()
		// Assert polling terminates with no draft.
		result := svc.Request(t.Context(), "chat")
		require.False(t, result.Pending)
		require.Empty(t, result.Suggestion)
	})
}

// TestHistoryCooldown checks that a failure before turn discovery also suppresses retries.
func TestHistoryCooldown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange unavailable history without a turn identifier.
		svc, history, _ := newChat(t)
		history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(History{}, errors.New("read failed"))
		// Act with a poll followed by another open.
		svc.Request(t.Context(), "chat")
		synctest.Wait()
		require.False(t, svc.Request(t.Context(), "chat").Pending)
		// Assert reopening cannot trigger a new read during cooldown.
		require.False(t, svc.Request(t.Context(), "chat").Pending)
	})
}

// TestSuggestionCooldown verifies retries require new demand after the cooldown.
func TestSuggestionCooldown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a failing backend.
		svc, history, runner := newChat(t)
		history.EXPECT().SuggestionHistory(gomock.Any(), "chat", int64(0)).Return(settled(), nil).Times(2)
		closed := 0
		runner.EXPECT().OpenSuggestion(gomock.Any(), gomock.Any()).Return(Session{
			Generate: func(context.Context, string) (string, error) { return "", errors.New("quota") },
			Close:    func() { closed++ },
		}, nil).Times(2)
		// Act and assert failure terminates polling until a later request.
		require.True(t, svc.Request(t.Context(), "chat").Pending)
		synctest.Wait()
		require.False(t, svc.Request(t.Context(), "chat").Pending)
		require.Equal(t, 1, closed)
		time.Sleep(failureCooldown)
		synctest.Wait()
		require.True(t, svc.Request(t.Context(), "chat").Pending)
		synctest.Wait()
	})
}
