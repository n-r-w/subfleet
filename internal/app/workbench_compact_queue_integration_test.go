//go:build integration

package app

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// checkPersistedCompactQueue verifies legacy commands are held before delivery and remain editable.
func checkPersistedCompactQueue(
	t *testing.T, ctx context.Context, daemon *Service, client *operator.ClientWithResponses, task string,
	snapshot func() *operator.WebTaskResponse, reader *bufio.Reader,
) {
	t.Helper()
	for _, n := range []int{0, 1} {
		// Arrange a command that was persisted before the ordinary-input guard existed.
		controls := snapshot().Chat.Controls
		item := controls.Queue[n]
		require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE managed_messages SET body=? WHERE owner=? AND pending=1 AND id=?`,
				"  /COMPACT now", task, item.Id)
			return err
		}))

		// Act by resuming the held group through the public API.
		op := fmt.Sprintf("resume-legacy-%d", n)
		r, err := client.ResumeQueueWithResponse(ctx, task, operator.WebResumeQueue{
			OperationId: op,
			Revision:    controls.QueueRevision,
		})
		require.NoError(t, err)
		require.NotNil(t, r.JSON202, string(r.Body))

		// Assert the failing receipt and the entire intact queue; the native mock allows no new Submit.
		for {
			result, err := client.GetOperationWithResponse(ctx, op)
			require.NoError(t, err)
			require.NotNil(t, result.JSON200)
			if result.JSON200.Disposition != chat.Admitted {
				require.Equal(t, chat.Failed, result.JSON200.Disposition)
				require.Contains(t, *result.JSON200.Error, chat.ErrReservedCompact.Error())
				break
			}
			readSSEFrame(t, reader)
		}
		controls = snapshot().Chat.Controls
		require.True(t, controls.Paused)
		require.Len(t, controls.Queue, 2)
		legacy := controls.Queue[n]
		require.Equal(t, item.Id, legacy.Id)

		// Act by editing the legacy message in place, then assert ordinary text was saved without dispatch.
		pause, err := client.PauseQueueWithResponse(ctx, task, operator.WebPauseQueue{
			OperationId: op + "-pause",
			EditOwner:   "tab",
			ItemId:      legacy.Id,
			Revision:    legacy.Revision,
		})
		require.NoError(t, err)
		require.NotNil(t, pause.JSON202, string(pause.Body))
		edit, err := upload.EditQueuedMessage(ctx, t, client, task, legacy.Id, operator.WebEditMessage{
			OperationId: op + "-edit",
			Binding:     nil,
			EditOwner:   "tab",
			Text:        item.Text,
			Revision:    *pause.JSON202.Revision,
			ImageIds:    nil,
		})
		require.NoError(t, err)
		require.NotNil(t, edit.JSON202, string(edit.Body))
		require.Equal(t, item.Text, snapshot().Chat.Controls.Queue[n].Text)
	}
}
