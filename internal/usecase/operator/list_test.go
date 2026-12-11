//go:build !integration

package operator

import (
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestListResolvesProjectsAndKeepsTheCurrentResult verifies filtering, live overlays, and unreadable launch data.
func TestListResolvesProjectsAndKeepsTheCurrentResult(t *testing.T) {
	t.Parallel()
	// Arrange aliases and nested worktrees, live faults at different sequences, and an unreadable saved launch.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	dirs := NewMockProjectDirResolver(ctrl)
	policy := NewMockCallerPolicy(ctrl)
	reads, failedReads := 0, 0
	decodeErr := errors.New("decode snapshot")
	svc := New(repo, source, dirs, policy, map[driver.Kind]LaunchReader{
		driver.PiRPC: func(saved SavedLaunch) (LaunchSelection, error) {
			reads++
			require.Equal(t, "saved original", string(saved.Snapshot))
			return LaunchSelection{
				BackendAgent: "NativeReviewer",
				Model:        "fixture-model",
			}, nil
		},
		driver.CodexAppServer: func(saved SavedLaunch) (LaunchSelection, error) {
			failedReads++
			require.Equal(t, "unreadable launch", string(saved.Snapshot))
			return LaunchSelection{
				BackendAgent: "unusable-agent",
				Model:        "unusable-model",
			}, decodeErr
		},
	})
	policy.EXPECT().ResolveSessionCaller("requested").Return("cross-project", true, nil)
	gomock.InOrder(
		dirs.EXPECT().ResolveWorkingDirectory("/nested-alias").Return("/root/nested", nil),
		dirs.EXPECT().ResolveWorkingDirectory("/root").Return("/root", nil),
		dirs.EXPECT().ResolveWorkingDirectory("/root-alias").Return("/root", nil),
		dirs.EXPECT().ResolveWorkingDirectory("/root-sibling").Return("/root-sibling", nil),
	)
	row := operatorTestView("sf-1", 4, state.Idle)
	another := operatorTestView("sf-2", 7, state.Idle)
	fault := operatorTestView("sf-1", 4, state.Error)
	stale := operatorTestView("sf-2", 6, state.Error)
	row.HasRuntime = true
	row.Outcome, row.Response = mo.Some(state.Failed), mo.Some("original")
	row.Failure = mo.Some(state.FailureError{
		Code:           "turn_failed",
		Message:        "original backend cause",
		Uncertain:      false,
		MayHaveEffects: false,
	})
	another.Outcome = mo.Some(state.Failed)
	another.Failure = mo.Some(state.FailureError{
		Code:           "turn_failed",
		Message:        "another original backend cause",
		Uncertain:      true,
		MayHaveEffects: false,
	})
	fault.Outcome, fault.Response = row.Outcome, row.Response
	fault.Failure = mo.Some(state.FailureError{
		Code:           "storage_write_failed",
		Message:        "original SQLite cause",
		Uncertain:      false,
		MayHaveEffects: false,
	})
	hint := state.AttachHint{
		SocketPath: "/private/socket",
		PaneID:     "%3",
	}
	created, updated, lastTurn := time.UnixMilli(1), time.UnixMilli(3), time.UnixMilli(2)
	record := SessionRecord{
		View:             row,
		Owner:            "orch-1",
		Caller:           "default",
		Backend:          "local",
		Driver:           "pi_rpc",
		CWD:              "/alias",
		PhysicalCWD:      "/root",
		BackendID:        "conversation",
		HandlerID:        "handler",
		InstalledVersion: "1.7.0",
		PromptNumber:     2,
		CreatedAt:        created,
		UpdatedAt:        updated,
		LastTurnAt:       mo.Some(lastTurn),
		Launch: SavedLaunch{
			Snapshot:        []byte("saved original"),
			HasManagedAgent: false,
		},
	}
	repo.EXPECT().ListOperatorSessions(gomock.Any(), gomock.Cond(func(query ListQuery) bool {
		return query.InactiveLimit == 20 && !query.InactiveSince.IsZero() && query.Scope.Caller.IsNone() &&
			len(query.Scope.Roots) == 2 && query.Scope.Roots[0] == "/root" && query.Scope.Roots[1] == "/root-sibling"
	})).Return([]SessionRecord{
		record,
		{
			View:             another,
			Owner:            "",
			Caller:           "",
			Backend:          "",
			Driver:           string(driver.CodexAppServer),
			CWD:              "",
			PhysicalCWD:      "",
			BackendID:        "",
			HandlerID:        "",
			InstalledVersion: "",
			PromptNumber:     0,
			CreatedAt:        time.Time{},
			UpdatedAt:        time.Time{},
			LastTurnAt:       mo.None[time.Time](),
			Launch: SavedLaunch{
				Snapshot:        []byte("unreadable launch"),
				HasManagedAgent: false,
			},
		},
	}, nil)
	source.EXPECT().InspectLiveSessions().Return(
		map[string]state.View{fault.ID: fault, stale.ID: stale}, map[string]state.AttachHint{another.ID: hint},
	)

	// Act by selecting the projects through a caller with permission to view all sessions.
	list, err := svc.ListSessions(t.Context(), controller.SessionSelection{
		Caller:       mo.Some("requested"),
		Projects:     []string{"/nested-alias", "/root", "/root-alias", "/root-sibling"},
		GitCommonDir: mo.None[string](),
	})

	// Assert the live failure keeps the original response, and a newer committed result wins over a stale fault.
	require.NoError(t, err)
	require.Equal(t, mo.Some("cross-project"), list.Caller)
	require.Len(t, list.Sessions, 2)
	require.Equal(t, 1, reads)
	got := list.Sessions[0].View
	require.Equal(t, state.Error, got.Status)
	require.Equal(t, row.Outcome, got.Outcome)
	require.Equal(t, row.Response, got.Response)
	require.Equal(t, row.Failure, got.Failure)
	require.True(t, got.HasRuntime)
	require.Equal(t, controller.SessionSummary{
		View:             got,
		Owner:            "orch-1",
		Caller:           "default",
		Backend:          "local",
		Driver:           "pi_rpc",
		CWD:              "/alias",
		PhysicalCWD:      "/root",
		BackendID:        "conversation",
		HandlerID:        "handler",
		InstalledVersion: "1.7.0",
		PromptNumber:     2,
		CreatedAt:        created,
		UpdatedAt:        updated,
		LastTurnAt:       mo.Some(lastTurn),
		BackendAgent:     mo.Some("NativeReviewer"),
		Model:            mo.Some("fixture-model"),
		WriteFault:       fault.Failure,
		AttachHint:       state.AttachHint{},
	}, list.Sessions[0])

	// Assert that a reader error omits both selectors without removing the row or replacing its committed failure.
	require.Equal(t, 1, failedReads)
	unreadable := list.Sessions[1]
	require.Equal(t, another, unreadable.View)
	require.Equal(t, mo.None[string](), unreadable.BackendAgent)
	require.Equal(t, mo.None[string](), unreadable.Model)
	require.True(t, unreadable.WriteFault.IsNone())
	require.Equal(t, hint, unreadable.AttachHint)
}

// operatorTestView builds a committed or live test result at a specified event boundary.
func operatorTestView(id string, seq int64, status state.Status) state.View {
	return state.View{
		ID:          id,
		LastSeq:     seq,
		Status:      status,
		LocalID:     id,
		Agent:       "",
		Description: "",
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	}
}
