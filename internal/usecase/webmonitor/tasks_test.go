//go:build !integration

package webmonitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestTaskOrdering keeps navigation grouping independent of recorded chat outcomes.
func TestTaskOrdering(t *testing.T) {
	t.Parallel()
	// Arrange an older working chat with newer activity, ties, and an unknown project.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	probes := NewMockCheckoutInspector(ctrl)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", probes, nil)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations).Times(3)
	outcomes := map[string]mo.Option[execution.Outcome]{
		"e": mo.Some(execution.Stopped),
		"g": mo.Some(execution.Failed),
		"h": mo.Some(execution.Completed),
	}
	rows := []TaskRow{
		navigationRow("a", "/alpha", chat.Working, 1, 9, outcomes["a"]),
		navigationRow("b", "/alpha", chat.Working, 2, 8, outcomes["b"]),
		navigationRow("c", "/alpha", chat.Working, 2, 8, outcomes["c"]),
		navigationRow("d", "", "external", 3, 7, outcomes["d"]),
		navigationRow("e", "/Zeta", chat.Ready, 4, 6, outcomes["e"]),
		navigationRow("f", "/Zeta", "created", 5, 5, outcomes["f"]),
		navigationRow("g", "/Zeta", chat.Failed, 4, 4, outcomes["g"]),
		navigationRow("h", "/Zeta", chat.Ready, 3, 3, outcomes["h"]),
	}
	for _, tc := range []struct {
		grouping    web.Grouping
		ids, groups []string
	}{
		{
			grouping: web.GroupProject,
			ids:      []string{"c", "b", "a", "f", "g", "e", "h", "d"},
			groups:   []string{"alpha", "Zeta", "Unknown project"},
		},
		{
			grouping: web.GroupActivity,
			ids:      []string{"c", "b", "a", "g", "f", "e", "h", "d"},
			groups:   []string{"working", "failed", "created", "finished", "external"},
		},
		{
			grouping: web.GroupFeed,
			ids:      []string{"a", "c", "b", "d", "e", "f", "g", "h"},
			groups:   []string{"feed"},
		},
	} {
		repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{
			Tasks:    slices.Clone(rows),
			Registry: CheckoutRegistry{},
		}, nil)
		source.EXPECT().InspectLiveFaults().Return(nil)
		source.EXPECT().ChatFaults().Return(nil)
		// Act before pagination so both section and row order are observable.
		page, err := svc.ListTasks(t.Context(), web.TasksQuery{
			Archived:       false,
			Grouping:       tc.grouping,
			Checkout:       mo.None[string](),
			Project:        mo.None[string](),
			Search:         mo.None[string](),
			HideExternal:   false,
			ActiveWorkflow: false,
			Limit:          len(rows),
			Offset:         0,
		})
		// Assert the section sequence, tie breaks, and unchanged recorded outcomes in each view.
		require.NoError(t, err)
		var ids, groups []string
		for _, card := range page.Tasks {
			ids = append(ids, card.ID)
			require.Equal(t, outcomes[card.ID], card.Outcome, card.ID)
			if tc.grouping == web.GroupActivity {
				require.Equal(t, card.Status, card.GroupKey)
			}
			for _, row := range rows {
				if row.ID == card.ID {
					require.Equal(t, row.CreatedAt, card.CreatedAt)
					break
				}
			}
		}
		names := make(map[string]string)
		for _, project := range page.Projects {
			names[project.Key] = project.Name
		}
		for _, group := range page.Groups {
			key := group.Key
			if tc.grouping == web.GroupProject {
				key = names[key]
			}
			groups = append(groups, key)
		}
		require.Equal(t, tc.groups, groups, string(tc.grouping))
		require.Equal(t, tc.ids, ids, string(tc.grouping))
	}
}

// blankCheckoutObservations supplies one plain-directory result per requested path.
func blankCheckoutObservations(_ context.Context, paths []string) ([]workspace.CheckoutInfo, error) {
	return make([]workspace.CheckoutInfo, len(paths)), nil
}

// TestArchiveSearchHint counts matching archived cards even when no active cards match.
func TestArchiveSearchHint(t *testing.T) {
	t.Parallel()
	// Arrange different active and archived projects with one archived external search match.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	probes := NewMockCheckoutInspector(ctrl)
	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "", probes, nil)
	probes.EXPECT().InspectCheckouts(t.Context(), gomock.Any()).DoAndReturn(blankCheckoutObservations)
	noOutcome := mo.None[execution.Outcome]()
	rows := []TaskRow{
		navigationRow("a", "/active", chat.Ready, 3, 5, noOutcome),
		navigationRow("b", "/archive", "external", 2, 4, noOutcome),
		navigationRow("c", "/older", chat.Ready, 1, 3, noOutcome),
	}
	rows[1].ArchivedAt, rows[2].ArchivedAt = mo.Some(time.UnixMilli(7)), mo.Some(time.UnixMilli(6))
	repo.EXPECT().ListTaskRows(t.Context(), gomock.Any()).Return(TaskNavigation{
		Tasks:    slices.Clone(rows),
		Registry: CheckoutRegistry{},
	}, nil)
	source.EXPECT().InspectLiveFaults().Return(nil)
	source.EXPECT().ChatFaults().Return(nil)
	// Act through active search with external cards hidden and a term only found in Archive.
	page, err := svc.ListTasks(t.Context(), web.TasksQuery{
		Archived:       false,
		Grouping:       web.GroupProject,
		Project:        mo.None[string](),
		Search:         mo.Some("ARCHIVE"),
		Checkout:       mo.None[string](),
		HideExternal:   true,
		ActiveWorkflow: false,
		Limit:          1,
		Offset:         0,
	})
	// Assert the hint and global count do not depend on active matches or page size.
	require.NoError(t, err)
	require.Empty(t, page.Tasks)
	require.Equal(t, mo.Some(int32(1)), page.ArchiveMatches)
	require.EqualValues(t, 2, page.ArchivedCount)
	require.Len(t, page.Projects, 1)
}

// TestManagedSetupProjection verifies callers see structured setup without modifying durable observations.
func TestManagedSetupProjection(t *testing.T) {
	t.Parallel()

	// Arrange a pending setup and its settled result carrying an issued credential.
	const raw = `{"orchestrator_token":"fixture-secret","subagents":[{"name":"coder"}]}`
	item := chat.Item{
		InterruptedAnswerID: mo.None[string](),
		ToolID:              "setup",
		ToolSubject:         "",
		ToolServer:          "subfleet",
		ToolOutput:          raw,
		ToolArgs:            map[string]any{"cwd": "/repo"},
		ToolFailed:          false,
		Images:              nil,
		MessageID:           0,
		AttemptID:           1,
		ID:                  "setup",
		Text:                raw,
		CallID:              "",
		Tool:                "init",
		TargetID:            "",
		Diagnostic:          "",
		Delivery:            "",
		Delta:               false,
	}
	pending := web.TaskActivity{
		ChildSettlement: mo.None[web.ChildSettlement](),
		ToolArgLinks:    nil,
		FileLinks:       nil,
		Action:          mo.None[delegation.Action](),
		Seq:             mo.None[int64](),
		Chat:            mo.Some(item),
		Cursor:          1,
		CreatedAt:       time.Time{},
		CompletedAt:     mo.None[time.Time](),
		Kind:            execution.EventKind(execution.ToolCall),
		SessionID:       mo.None[string](),
		PromptNumber:    mo.None[int64](),
		Outcome:         mo.None[execution.Outcome](),
		StoppedBy:       mo.None[string](),
		Workflow:        mo.None[workflow.Event](),
		WorkflowCall:    mo.None[web.WorkflowCall](),
		Subagent:        mo.None[web.TranscriptSubagentCall](),
		Hidden:          false,
		Update:          false,
	}
	result := pending
	result.Cursor, result.Kind = 2, execution.EventKind(execution.ToolResult)

	// Act by projecting both phases through the shared timeline mapper.
	applyTaskProjection(&pending, attemptProjection{})
	applyTaskProjection(&result, attemptProjection{})

	// Assert the terminal credentials stay in source evidence and the call remains visible.
	require.Equal(t, "pending", pending.Subagent.MustGet().State)
	require.Equal(t, "/repo", pending.Subagent.MustGet().CWD)
	require.Empty(t, pending.Subagent.MustGet().InitSubagents)
	require.Equal(t, "succeeded", result.Subagent.MustGet().State)
	require.Equal(t, "coder", result.Subagent.MustGet().InitSubagents[0].Name)
	require.Empty(t, result.Subagent.MustGet().RawResult)
	require.Empty(t, result.Chat.MustGet().Text)
	require.False(t, result.Hidden)
	require.JSONEq(t, raw, item.Text)
}

// navigationRow supplies a task record with independently controlled timestamps and chat outcome.
func navigationRow(
	id, path, status string, created, latest int64, outcome mo.Option[execution.Outcome],
) TaskRow {
	managed := status != "external"
	state := chat.State{
		Stopping:   false,
		ID:         id,
		Epoch:      0,
		Version:    execution.Version{},
		Status:     status,
		Delivery:   "",
		Outcome:    outcome,
		Diagnostic: "",
		Blocked:    false,
		Controls:   chat.Controls{},
		Queue:      nil,
		Active:     mo.None[chat.Action](),
	}
	return TaskRow{
		WorktreeID:       mo.None[string](),
		ArchivedAt:       mo.None[time.Time](),
		Waiting:          false,
		Chat:             mo.TupleToOption(state, managed),
		ID:               id,
		Configuration:    mo.TupleToOption("Review", managed),
		Title:            mo.None[string](),
		Registered:       managed,
		CWD:              path,
		PhysicalCWD:      path,
		GitCommonDir:     "",
		Initiator:        "",
		Description:      "",
		ActiveCount:      0,
		CreatedAt:        time.UnixMilli(created),
		LatestActivityAt: time.UnixMilli(latest),
		Cursor:           0,
		Workflow:         mo.None[RunRow](),
	}
}
