//go:build !integration

package workbench

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestRemovedCheckoutReceiptReplay preserves prior receipts while rejecting new execution.
func TestRemovedCheckoutReceiptReplay(t *testing.T) {
	t.Parallel()
	// Arrange a previously admitted open and a checkout that has since been removed.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	reads := NewMockInspection(ctrl)
	workspaces := NewMockWorkspaces(ctrl)
	svc := New(nil, nil, reads, nil, nil, workspaces)
	command := web.Command{
		ID:          "previous",
		Kind:        chat.Open,
		Target:      "task",
		Workspace:   web.Workspace{},
		PhysicalCWD: "",
		Request:     chat.Request{},
	}
	receipt := chat.Receipt{
		Members:                   nil,
		Binding:                   mo.None[chat.PromptBinding](),
		AcceptedAtMS:              mo.None[int64](),
		EditRevision:              mo.None[int64](),
		AdmissionCursor:           0,
		PlacementCursor:           0,
		QueueRevision:             0,
		CommittedSteeringRevision: 0,
		Images:                    nil,
		Delivery:                  "",
		OperationID:               command.ID,
		TaskID:                    command.Target,
		Kind:                      "",
		Epoch:                     0,
		AttemptID:                 0,
		Disposition:               "",
		Diagnostic:                "",
		ItemID:                    0,
		Revision:                  0,
		RunID:                     "",
		Text:                      "",
	}
	reads.EXPECT().ReadReceipt(ctx, command.ID).Return(intent(command), receipt, nil)

	// Act and assert that replay does not query worktree availability.
	got, err := svc.Execute(ctx, command)
	require.NoError(t, err)
	require.Equal(t, receipt, got)

	// Arrange a previously committed correction edit against one saved correction.
	mutation := command
	mutation.ID, mutation.Kind, mutation.CorrectionID = "hold", chat.SteerHold, "correction"
	mutation.EditOwner = "editor"
	savedIntent := intent(mutation).ForCorrection(mutation.CorrectionID)
	correctionReceipt := receipt
	correctionReceipt.OperationID = mutation.ID
	reads.EXPECT().ReadReceipt(ctx, mutation.ID).Return(savedIntent, correctionReceipt, nil).Times(2)

	// Act and assert that retrying the same edit returns its receipt without invoking execution.
	got, err = svc.Execute(ctx, mutation)
	require.NoError(t, err)
	require.Equal(t, correctionReceipt, got)

	// Act and assert that the same mutation ID cannot be replayed against a different correction.
	mutation.CorrectionID = "other"
	_, err = svc.Execute(ctx, mutation)
	require.ErrorIs(t, err, chat.ErrConflict)

	// Arrange a new operation rather than a replay.
	command.ID = "fresh"
	gomock.InOrder(
		reads.EXPECT().ReadReceipt(ctx, command.ID).Return(chat.Intent{}, chat.Receipt{}, nil),
		workspaces.EXPECT().WorktreeRemovedForTask(ctx, command.Target).Return(true, nil),
	)

	// Act and assert the checkout rejects new execution before admission.
	_, err = svc.Execute(ctx, command)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
}
