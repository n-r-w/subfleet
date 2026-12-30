//go:build integration

package app

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// compactTurnRecoverRemoved identifies the crash scenario with a missing checkout and an acknowledged reply.
const compactTurnRecoverRemoved = "compact-turn-recover-removed"

// checkCompactionTurnRecovery verifies both admitted receipts settle and no native work is replayed.
func checkCompactionTurnRecovery(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, dir string,
	queue []operator.WebPendingMessage, snapshot func() *operator.WebTaskResponse,
	restart func() *operator.ClientWithResponses,
) {
	t.Helper()
	readReceipt := func(c *operator.ClientWithResponses, id string) *operator.WebReceipt {
		t.Helper()
		reply, err := c.GetOperationWithResponse(ctx, id)
		require.NoError(t, err)
		require.NotNil(t, reply.JSON200)
		return reply.JSON200
	}

	// Arrange an acknowledged Send with compaction still waiting behind its reply.
	before := readReceipt(client, "prose")
	require.Equal(t, new(string(execution.Acknowledged)), before.Delivery)
	require.Equal(t, chat.Admitted, before.Disposition)
	require.Equal(t, chat.Admitted, readReceipt(client, "compaction").Disposition)
	parked := dir + ".parked"
	require.NoError(t, os.Rename(dir, parked))
	restored := false
	t.Cleanup(func() {
		if !restored {
			require.NoError(t, os.Rename(parked, dir))
		}
	})

	assertSettled := func(c *operator.ClientWithResponses) {
		t.Helper()
		// Assert recovery preserves delivery evidence and settles both receipts without dispatching the held queue.
		send := readReceipt(c, "prose")
		require.Equal(t, chat.Failed, send.Disposition)
		require.Equal(t, before.AttemptId, send.AttemptId)
		require.Equal(t, before.Delivery, send.Delivery)
		require.Equal(t, chat.Failed, readReceipt(c, "compaction").Disposition)
		view := snapshot()
		require.Equal(t, chat.Released, view.Chat.Status)
		require.Equal(t, new(operator.WebSessionOutcomeFailed), view.Chat.Outcome)
		require.Equal(t, before.Epoch, view.Chat.Epoch)
		require.True(t, view.Chat.Controls.Paused)
		require.Equal(t, queue, view.Chat.Controls.Queue)
	}

	// Act by recovering with the checkout missing. The driver mock permits only the initial open.
	assertSettled(restart())

	// Act by restoring the checkout and recovering again; neither operation may revive.
	require.NoError(t, os.Rename(parked, dir))
	restored = true
	assertSettled(restart())
}

// checkWorkbenchCompactionReopen covers a TTL-released conversation, fresh capability validation, and cold recovery.
func checkWorkbenchCompactionReopen(
	t *testing.T, ctx context.Context, daemon *Service, id, dir, scenario string, open fixtureOpen,
	snapshot func() *operator.WebTaskResponse, receiveOpen func() fixtureOpen, listTools func(fixtureOpen),
	watch func(int64, string), client func() *operator.ClientWithResponses, restart func(),
	submitted <-chan uc.Input, done chan<- error,
) {
	t.Helper()
	// Arrange a completed turn with a bound native session and live compaction support.
	capability := func(o fixtureOpen, supported bool) {
		t.Helper()
		e := uc.NewBarrierEvent(uc.CapabilitiesChanged, o.request.Request.Epoch)
		e.Capabilities.Revision, e.Capabilities.Compact = 2, supported
		require.NoError(t, e.Publish(ctx, o.events))
	}
	settle := func(o fixtureOpen, text string) {
		t.Helper()
		input := receiveStarting(t, ctx, submitted)
		require.Equal(t, text, input.Text)
		for _, kind := range []uc.DriverEventKind{uc.GuidedInputSent, uc.TurnAccepted} {
			require.NoError(t, uc.NewBarrierEvent(kind, o.request.Request.Epoch).ForAttempt(input.AttemptID).
				Publish(ctx, o.events))
		}
		done <- nil
		e := uc.NewSettlementEvent(o.request.Request.Epoch, execution.Settlement{}).ForAttempt(input.AttemptID)
		e.Ack = make(chan error, 1)
		require.NoError(t, e.Publish(ctx, o.events))
	}
	setIdleTTL := func(seconds int) {
		t.Helper()
		require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE managed_conversations
 SET settings=json_set(settings,'$.IdleTTLSeconds',?) WHERE owner=?`, seconds, id)
			return err
		}))
	}
	capability(open, true)
	r, err := upload.SendMessage(ctx, t, client(), id, operator.WebMessage{
		OperationId:        "before-ttl",
		Text:               "remember this",
		Binding:            nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		SteerAttempt:       nil,
	})
	require.NoError(t, err)
	require.NotNil(t, r.JSON202)
	// Arm the short TTL only after admission to prevent eviction during fixture setup under load.
	setIdleTTL(1)
	settle(open, "remember this")
	watch(0, chat.Released)
	setIdleTTL(0)
	released := snapshot()
	require.True(t, released.Chat.Controls.CanCompact)

	// Act by requesting compaction on the released epoch and queueing a follow-up during reopen.
	const operation = "after-ttl"
	admitted, err := client().CompactTaskWithResponse(ctx, id, operator.WebCompact{
		OperationId:        operation,
		Epoch:              released.Chat.Epoch,
		CapabilityRevision: 2,
	})
	require.NoError(t, err)
	require.NotNil(t, admitted.JSON202, string(admitted.Body))
	require.Greater(t, admitted.JSON202.Epoch, released.Chat.Epoch)
	reopened := receiveOpen()
	require.EqualValues(t, admitted.JSON202.Epoch, reopened.request.Request.Epoch)
	require.Equal(t, "native", reopened.request.Request.BackendID)
	queued, err := upload.QueueMessage(ctx, t, client(), id, operator.WebQueuedMessage{
		OperationId: "during-reopen",
		Text:        "follow-up",
		Binding:     nil,
	})
	require.NoError(t, err)
	require.NotNil(t, queued.JSON202, string(queued.Body))
	require.Equal(t, chat.Starting, snapshot().Chat.Status)

	// Act by letting readiness complete, simulating loss of the checkout or restarting before readiness.
	want, wantStatus := chat.Done, chat.Ready
	switch scenario {
	case "compact-reopen-recover":
		restart()
		reopened = receiveOpen()
		require.Greater(t, reopened.request.Request.Epoch, uint64(admitted.JSON202.Epoch))
		capability(reopened, true)
		listTools(reopened)
	case "compact-reopen-recover-removed":
		parked := dir + ".parked"
		require.NoError(t, os.Rename(dir, parked))
		t.Cleanup(func() { require.NoError(t, os.Rename(parked, dir)) })
		restart()
		want, wantStatus = chat.Failed, chat.Released
	case "compact-reopen-removed":
		done <- nil
		want, wantStatus = chat.Failed, chat.Released
	default:
		supported := scenario != "compact-reopen-lost"
		capability(reopened, supported)
		listTools(reopened)
		if !supported {
			want = chat.Failed
		}
	}
	if want == chat.Done {
		receiveStarting(t, ctx, reopened.commandStarted)
		require.Len(t, snapshot().Chat.Controls.Queue, 1)
		done <- nil
		settle(reopened, "follow-up")
	} else if scenario != "compact-reopen-recover-removed" {
		watch(0, wantStatus)
	}
	// Assert the original receipt keeps its assigned epoch and unsuccessful compaction holds the queue.
	finished, err := client().GetOperationWithResponse(ctx, operation)
	require.NoError(t, err)
	require.NotNil(t, finished.JSON200)
	require.Equal(t, admitted.JSON202.Epoch, finished.JSON200.Epoch)
	require.Equal(t, want, finished.JSON200.Disposition)
	require.Equal(t, released.Workflows, snapshot().Workflows)
	if want == chat.Failed {
		controls := snapshot().Chat.Controls
		require.True(t, controls.Paused)
		require.Len(t, controls.Queue, 1)
	}
}
