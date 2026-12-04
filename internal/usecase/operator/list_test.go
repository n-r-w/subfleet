//go:build !integration

package operator

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	controller "github.com/n-r-w/subfleet-go/internal/controller/http"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestListResolvesProjectsAndKeepsTheCurrentResult verifies filtering inputs and sequence-matched live overlays.
func TestListResolvesProjectsAndKeepsTheCurrentResult(t *testing.T) {
	t.Parallel()
	// Arrange aliases and nested worktrees, one current fault and a stale fault for a later committed result.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	dirs := NewMockProjectDirResolver(ctrl)
	policy := NewMockCallerPolicy(ctrl)
	svc := New(repo, source, dirs, policy)
	policy.EXPECT().ResolveInitialCaller("requested").Return("cross-project", nil)
	policy.EXPECT().CanViewAllSessions("cross-project").Return(true, nil)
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
		Code: "turn_failed", Message: "original backend cause", Uncertain: false, MayHaveEffects: false,
	})
	fault.Outcome, fault.Response = row.Outcome, row.Response
	fault.Failure = mo.Some(state.FailureError{
		Code: "storage_write_failed", Message: "original SQLite cause", Uncertain: false, MayHaveEffects: false,
	})
	hint := state.AttachHint{SocketPath: "/private/socket", PaneID: "%3"}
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
	}
	repo.EXPECT().ListOperatorSessions(gomock.Any(), gomock.Cond(func(query ListQuery) bool {
		return query.InactiveLimit == 20 && !query.InactiveSince.IsZero() && query.Scope.Caller.IsNone() &&
			len(query.Scope.Roots) == 2 && query.Scope.Roots[0] == "/root" && query.Scope.Roots[1] == "/root-sibling"
	})).Return([]SessionRecord{
		record, {
			View: another, Owner: "", Caller: "", Backend: "", Driver: "", CWD: "", PhysicalCWD: "",
			BackendID: "", HandlerID: "", InstalledVersion: "", PromptNumber: 0,
			CreatedAt: time.Time{}, UpdatedAt: time.Time{}, LastTurnAt: mo.None[time.Time](),
		},
	}, nil)
	source.EXPECT().InspectLiveSessions().Return(
		map[string]state.View{fault.ID: fault, stale.ID: stale}, map[string]state.AttachHint{another.ID: hint},
	)

	// Act by selecting the projects through a caller with permission to view all sessions.
	list, err := svc.ListSessions(t.Context(), controller.SessionSelection{
		Caller: mo.Some("requested"), Projects: []string{"/nested-alias", "/root", "/root-alias", "/root-sibling"},
	})

	// Assert the live failure keeps the original response, and a newer committed result wins over a stale fault.
	require.NoError(t, err)
	require.Equal(t, mo.Some("cross-project"), list.Caller)
	require.Len(t, list.Sessions, 2)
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
		WriteFault:       fault.Failure,
		AttachHint:       state.AttachHint{},
	}, list.Sessions[0])
	require.Equal(t, another, list.Sessions[1].View)
	require.True(t, list.Sessions[1].WriteFault.IsNone())
	require.Equal(t, hint, list.Sessions[1].AttachHint)
}

// operatorTestView builds a committed or live test result at a specified event boundary.
func operatorTestView(id string, seq int64, status state.Status) state.View {
	return state.View{
		ID: id, LastSeq: seq, Status: status, LocalID: id, Agent: "", Description: "", HasRuntime: false,
		Outcome: mo.None[state.Outcome](), Response: mo.None[string](), Failure: mo.None[state.FailureError](),
	}
}
