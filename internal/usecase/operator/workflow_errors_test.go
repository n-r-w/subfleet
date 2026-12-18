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
)

// TestWorkflowErrorsIncludesCrossRepoDelegatedSessions verifies chain fallback, caching, and initiator strictness.
func TestWorkflowErrorsIncludesCrossRepoDelegatedSessions(t *testing.T) {
	t.Parallel()

	// Arrange recent failures: local, visible cross-repo child (twice to check cache), hidden cross-repo child,
	// standalone out-of-scope, and initiator mismatch.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	dirs := NewMockProjectDirResolver(ctrl)
	workflows := NewMockWorkflowDiagnostics(ctrl)
	svc := New(repo, source, dirs, workflows, nil, nil)

	now := time.UnixMilli(10_000).UTC()
	dirs.EXPECT().ResolveWorkingDirectory("/repo-a").Return("/repo-a", nil)
	workflows.EXPECT().RecentFailures().Return([]WorkflowFailure{
		{
			Origin: delegation.Origin{
				Initiator:    "orchestrator",
				CWD:          "/repo-a",
				PhysicalCWD:  "/repo-a",
				GitCommonDir: mo.None[string](),
			},
			SessionID:  mo.None[string](),
			RunID:      mo.Some("wf-local"),
			OccurredAt: now,
			Operation:  "workflow_activate",
			Cause:      errors.New("local failure"),
		},
		{
			Origin: delegation.Origin{
				Initiator:    "orchestrator",
				CWD:          "/repo-b",
				PhysicalCWD:  "/repo-b",
				GitCommonDir: mo.None[string](),
			},
			SessionID:  mo.Some("sf-visible"),
			RunID:      mo.Some("wf-child-1"),
			OccurredAt: now.Add(time.Second),
			Operation:  "workflow_transition",
			Cause:      errors.New("child failure 1"),
		},
		{
			Origin: delegation.Origin{
				Initiator:    "orchestrator",
				CWD:          "/repo-b",
				PhysicalCWD:  "/repo-b",
				GitCommonDir: mo.None[string](),
			},
			SessionID:  mo.Some("sf-visible"),
			RunID:      mo.Some("wf-child-2"),
			OccurredAt: now.Add(2 * time.Second),
			Operation:  "workflow_exit",
			Cause:      errors.New("child failure 2"),
		},
		{
			Origin: delegation.Origin{
				Initiator:    "orchestrator",
				CWD:          "/repo-c",
				PhysicalCWD:  "/repo-c",
				GitCommonDir: mo.None[string](),
			},
			SessionID:  mo.Some("sf-hidden"),
			RunID:      mo.Some("wf-hidden"),
			OccurredAt: now.Add(3 * time.Second),
			Operation:  "workflow_transition",
			Cause:      errors.New("unrelated failure"),
		},
		{
			Origin: delegation.Origin{
				Initiator:    "orchestrator",
				CWD:          "/repo-c",
				PhysicalCWD:  "/repo-c",
				GitCommonDir: mo.None[string](),
			},
			SessionID:  mo.None[string](),
			RunID:      mo.Some("wf-standalone-other"),
			OccurredAt: now.Add(4 * time.Second),
			Operation:  "workflow_activate",
			Cause:      errors.New("standalone other"),
		},
		{
			Origin: delegation.Origin{
				Initiator:    "other-agent",
				CWD:          "/repo-b",
				PhysicalCWD:  "/repo-b",
				GitCommonDir: mo.None[string](),
			},
			SessionID:  mo.Some("sf-visible"),
			RunID:      mo.Some("wf-wrong-initiator"),
			OccurredAt: now.Add(5 * time.Second),
			Operation:  "workflow_transition",
			Cause:      errors.New("wrong initiator"),
		},
	})

	locationScope := Scope{
		Root:         mo.Some("/repo-a"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.None[string](),
	}
	repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-visible", locationScope).Return(mo.Some[int64](2), nil).Times(1)
	repo.EXPECT().FindHistoryBoundary(gomock.Any(), "sf-hidden", locationScope).Return(mo.None[int64](), nil).Times(1)

	// Act by querying WorkflowErrors scoped to /repo-a and initiator=orchestrator.
	got, err := svc.WorkflowErrors(t.Context(), controller.SessionSelection{
		Project:      mo.Some("/repo-a"),
		GitCommonDir: mo.None[string](),
		Initiator:    mo.Some("orchestrator"),
	})

	// Assert local and visible cross-repo failures are returned while hidden, standalone, and wrong-initiator are omitted.
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, mo.Some("wf-local"), got[0].RunID)
	require.Equal(t, mo.Some("wf-child-1"), got[1].RunID)
	require.Equal(t, mo.Some("wf-child-2"), got[2].RunID)
}
