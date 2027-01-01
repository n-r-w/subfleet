//go:build !integration

package execution

import (
	"context"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestOutputChangeDistinguishesDeliveryMetadata checks that only steady output uses the output lane.
func TestOutputChangeDistinguishesDeliveryMetadata(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		kind        execution.OutputKind
		delivery    execution.Attempt
		used        int64
		provisional mo.Option[string]
		want        bool
	}{
		{"diagnostic before acceptance", execution.Diagnostic, execution.Dispatching, 0, mo.Some("pending"), true},
		{"first acceptance", execution.Text, execution.Dispatching, 0, mo.Some("pending"), false},
		{"used revision", execution.Text, execution.Acknowledged, 0, mo.None[string](), false},
		{"handle promotion", execution.Thinking, execution.Acknowledged, 1, mo.Some("pending"), false},
		{"steady tool output", execution.ToolResult, execution.Acknowledged, 1, mo.None[string](), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a managed record at the selected acceptance boundary.
			var r ManagedRecord
			r.State.ID = "orch"
			r.State.Delivery, r.State.Controls.UsedRevision = tc.delivery, tc.used
			r.Selection.Revision = 1
			r.NativeID, r.ProvisionalID = "native", tc.provisional
			var p execution.Progress
			p.Kind = tc.kind

			// Act by building the transition.
			c, err := outputChange(r, NewOutputEvent(1, p))

			// Assert classification and that diagnostics never acknowledge delivery.
			require.NoError(t, err)
			require.Equal(t, tc.want, c.OutputOnly)
			if tc.kind == execution.Diagnostic {
				require.Equal(t, r.State.Delivery, c.Record.State.Delivery)
				require.Equal(t, r.State.Controls.UsedRevision, c.Record.State.Controls.UsedRevision)
				require.Equal(t, r.ProvisionalID, c.Record.ProvisionalID)
			}
		})
	}
}

// TestChatApplyPublication verifies that commit success and metadata determine which lane is announced.
func TestChatApplyPublication(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		kind         execution.OutputKind
		body         string
		result       error
		title        string
		following    bool
		wantRootText bool
	}{
		{"nonblank text", execution.Text, "answer", nil, "", false, true},
		{"blank text", execution.Text, " \u2003\n", nil, "", false, false},
		{"thinking", execution.Thinking, "reason", nil, "", false, false},
		{"diagnostic", execution.Diagnostic, "notice", nil, "", false, false},
		{"title", execution.Text, "answer", nil, "Title", false, false},
		{"following attempt", execution.Text, "answer", nil, "", true, false},
		{"rejected commit", execution.Text, "answer", ErrStaleHandle, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a writer that evaluates the decision before returning its commit result.
			ctrl := gomock.NewController(t)
			store, publisher := NewMockManagedRepository(ctrl), NewMockLivePublisher(ctrl)
			var a chatActor
			a.id, a.epoch, a.manager = "orch", 1, &Service{}
			a.manager.managed.services.Store, a.manager.live = store, publisher
			var r ManagedRecord
			r.State.ID, r.State.Epoch, r.State.Delivery = a.id, a.epoch, execution.Acknowledged
			var p execution.Progress
			p.Kind, p.Text = tc.kind, tc.body
			store.EXPECT().
				ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
				DoAndReturn(
					func(
						_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
					) (ChangeResult, error) {
						c, err := decide(r)
						require.NoError(t, err)
						return decidedResult(r, c, chat.Receipt{}), tc.result
					},
				)
			// Assert the expected lane, with no publication for a rejected write.
			if tc.result == nil {
				if tc.title != "" || tc.following {
					publisher.EXPECT().ExecutionCommitted(a.id)
				} else {
					publisher.EXPECT().OutputCommitted(a.id, tc.wantRootText)
				}
			}

			// Act through the actor's writer callback.
			err := a.apply(t.Context(), func(record ManagedRecord) (ManagedChange, error) {
				c, err := outputChange(record, NewOutputEvent(1, p))
				c.Title = tc.title
				if tc.following {
					c.Following = mo.Some(c.Record)
				}
				return c, err
			})
			require.ErrorIs(t, err, tc.result)
		})
	}
}
