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
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestListResolvesProjectsAndKeepsTheCurrentResult verifies filtering, live overlays, and unreadable launch data.
func TestListResolvesProjectsAndKeepsTheCurrentResult(t *testing.T) {
	t.Parallel()
	// Arrange aliases and nested worktrees, live faults at different execution revisions, and an unreadable saved launch.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	dirs := NewMockProjectDirResolver(ctrl)
	reads, failedReads := 0, 0
	decodeErr := errors.New("decode snapshot")
	svc := New(repo, source, dirs, nil, nil, map[driver.Kind]LaunchReader{
		driver.PiRPC: func(saved driver.SavedLaunch) (driver.LaunchSelection, error) {
			reads++
			require.Equal(t, "saved original", string(saved.Snapshot))
			return driver.LaunchSelection{
				BackendAgent: "NativeReviewer",
				Model:        "fixture-model",
				Thinking:     "high",
			}, nil
		},
		driver.CodexAppServer: func(saved driver.SavedLaunch) (driver.LaunchSelection, error) {
			failedReads++
			require.Equal(t, "unreadable launch", string(saved.Snapshot))
			return driver.LaunchSelection{
				BackendAgent: "unusable-agent",
				Model:        "unusable-model",
				Thinking:     "unusable-thinking",
			}, decodeErr
		},
	})

	dirs.EXPECT().ResolveWorkingDirectory("/root-alias").Return("/root", nil)
	row := operatorTestView("sf-1", 4, execution.Idle)
	another := operatorTestView("sf-2", 7, execution.Idle)
	fault := operatorTestView("sf-1", 4, execution.Error)
	row.LastSeq++ // A workflow event followed the write fault.
	stale := operatorTestView("sf-2", 6, execution.Error)
	row.HasRuntime = true
	row.Outcome, row.Response = mo.Some(execution.Failed), mo.Some("original")
	row.Failure = mo.Some(execution.FailureError{
		Code:           "turn_failed",
		Cause:          errors.New("original backend cause"),
		Uncertain:      false,
		MayHaveEffects: false,
	})
	another.Outcome = mo.Some(execution.Failed)
	another.Failure = mo.Some(execution.FailureError{
		Code:           "turn_failed",
		Cause:          errors.New("another original backend cause"),
		Uncertain:      true,
		MayHaveEffects: false,
	})
	fault.Outcome, fault.Response = row.Outcome, row.Response
	fault.Failure = mo.Some(execution.FailureError{
		Code:           "storage_write_failed",
		Cause:          errors.New("original SQLite cause"),
		Uncertain:      false,
		MayHaveEffects: false,
	})
	hint := execution.AttachHint{
		SocketPath: "/private/socket",
		PaneID:     "%3",
	}
	created, updated, lastTurn := time.UnixMilli(1), time.UnixMilli(3), time.UnixMilli(2)
	record := SessionRecord{
		View:             row,
		Owner:            "orch-1",
		Initiator:        "requested",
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
		Launch: driver.SavedLaunch{
			Snapshot:        []byte("saved original"),
			HasManagedAgent: false,
		},
	}
	repo.EXPECT().ListOperatorSessions(gomock.Any(), gomock.Cond(func(query ListQuery) bool {
		return query.InactiveLimit == 20 && !query.InactiveSince.IsZero() &&
			query.Scope.Initiator == mo.Some("requested") &&
			query.Scope.Root == mo.Some("/root") &&
			query.Scope.GitCommonDir.IsNone()
	})).Return([]SessionRecord{
		record,
		{
			View:             another,
			Owner:            "",
			Initiator:        "requested",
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
			Launch: driver.SavedLaunch{
				Snapshot:        []byte("unreadable launch"),
				HasManagedAgent: false,
			},
		},
	}, nil)
	source.EXPECT().InspectLiveSessions().Return(
		map[string]delegation.View{fault.ID: fault, stale.ID: stale}, map[string]execution.AttachHint{another.ID: hint},
	)

	// Act by selecting the project with an exact initiating agent.
	list, err := svc.ListSessions(t.Context(), controller.SessionSelection{
		Initiator:    mo.Some("requested"),
		Project:      mo.Some("/root-alias"),
		GitCommonDir: mo.None[string](),
	})

	// Assert the live failure keeps the original response, and a newer committed result wins over a stale fault.
	require.NoError(t, err)
	require.Equal(t, mo.Some("requested"), list.Initiator)
	require.Len(t, list.Sessions, 2)
	require.Equal(t, 1, reads)
	got := list.Sessions[0].View
	require.Equal(t, execution.Error, got.Status)
	require.Equal(t, row.Outcome, got.Outcome)
	require.Equal(t, row.Response, got.Response)
	require.Equal(t, row.Failure, got.Failure)
	require.True(t, got.HasRuntime)
	require.Equal(t, controller.SessionSummary{
		View:             got,
		Owner:            "orch-1",
		Initiator:        "requested",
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
		Thinking:         mo.Some("high"),
		WriteFault:       fault.Failure,
		AttachHint:       execution.AttachHint{},
	}, list.Sessions[0])

	// Assert that a reader error omits all selectors without removing the row or replacing its committed failure.
	require.Equal(t, 1, failedReads)
	unreadable := list.Sessions[1]
	require.Equal(t, another, unreadable.View)
	require.Equal(t, mo.None[string](), unreadable.BackendAgent)
	require.Equal(t, mo.None[string](), unreadable.Model)
	require.Equal(t, mo.None[string](), unreadable.Thinking)
	require.True(t, unreadable.WriteFault.IsNone())
	require.Equal(t, hint, unreadable.AttachHint)
}

// TestListGitCommonDirValidationAndWindow checks invalid GitCommonDir rejection and 24-hour windowing.
func TestListGitCommonDirValidationAndWindow(t *testing.T) {
	t.Parallel()
	// Arrange an operator service with mocked dependencies.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	dirs := NewMockProjectDirResolver(ctrl)
	svc := New(repo, source, dirs, nil, nil, nil)

	// Act and assert invalid Git common directories are rejected before hitting the repository.
	for _, bad := range []string{"", "relative/path"} {
		_, err := svc.ListSessions(t.Context(), controller.SessionSelection{
			Initiator:    mo.None[string](),
			Project:      mo.None[string](),
			GitCommonDir: mo.Some(bad),
		})
		require.ErrorIs(t, err, controller.ErrInvalidProject)
	}

	// Arrange a Git-common-dir-only query and verify the inactive window and limit are enabled.
	repo.EXPECT().ListOperatorSessions(gomock.Any(), gomock.Cond(func(query ListQuery) bool {
		return query.InactiveLimit == inactiveLimit && !query.InactiveSince.IsZero() &&
			query.Scope.Root.IsNone() && query.Scope.GitCommonDir == mo.Some("/repo/.git")
	})).Return(nil, nil)
	source.EXPECT().InspectLiveSessions().Return(nil, nil)

	// Act by listing sessions filtered only by GitCommonDir.
	listing, err := svc.ListSessions(t.Context(), controller.SessionSelection{
		Initiator:    mo.None[string](),
		Project:      mo.None[string](),
		GitCommonDir: mo.Some("/repo/.git"),
	})

	// Assert the listing succeeds with no sessions.
	require.NoError(t, err)
	require.Empty(t, listing.Sessions)
}

// operatorTestView builds a committed or live test result at a specified event boundary.
func operatorTestView(id string, seq int64, status execution.Status) delegation.View {
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            id,
		Version: execution.Version{
			Revision:  seq,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      seq,
		Status:       status,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	return delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     id,
		Agent:       "",
		Description: "",
	}
}
