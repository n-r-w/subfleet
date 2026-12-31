//go:build !integration

package live

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestForgetTasksDeliversEachBatch verifies independent delivery to two tabs and both history IDs.
func TestForgetTasksDeliversEachBatch(t *testing.T) {
	t.Parallel()
	// Arrange two subscribers and both task and session history tails.
	svc := New()
	first, takeFirst, closeFirst := svc.SubscribeDeletedTasks()
	defer closeFirst()
	second, takeSecond, closeSecond := svc.SubscribeDeletedTasks()
	defer closeSecond()
	task, closeTask := svc.SubscribeHistory("orch-1")
	defer closeTask()
	session, closeSession := svc.SubscribeHistory("sf-1")
	defer closeSession()
	svc.PublishChatFault(chat.State{
		ContextUsage:        mo.None[execution.ContextUsage](),
		SessionUsage:        mo.None[execution.SessionUsage](),
		Stopping:            false,
		ClosedToCorrections: false,
		ID:                  "orch-1",
		Epoch:               0,
		Version:             execution.Version{},
		Status:              "",
		Delivery:            "",
		Outcome:             mo.None[execution.Outcome](),
		Diagnostic:          "",
		Blocked:             false,
		Controls:            chat.Controls{},
		Queue:               nil,
		Compaction:          mo.None[string](),
		Active:              mo.None[chat.Action](),
		ConfiguredSelection: mo.None[chat.Selection](),
		LaunchFailed:        false,
	})
	svc.PublishFault(delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		State:              execution.Reserve("sf-1"),
		ResultAttempt:      mo.None[int64](),
		LocalID:            "",
		Agent:              "",
		Description:        "",
	})
	svc.SetAttachHint("sf-1", execution.AttachHint{
		SocketPath: "/fixture.sock",
		PaneID:     "%1",
	})
	fleet := svc.SubscribeChanges()

	// Act before either subscriber drains the pending deletions.
	svc.ForgetTasks([]string{"orch-1"}, []string{"sf-1"})
	svc.ForgetTasks([]string{"orch-2"}, nil)

	// Assert each tab receives both IDs and every affected reader is woken.
	for _, wake := range []<-chan struct{}{first, second, task, session, fleet} {
		select {
		case <-wake:
		default:
			t.Fatal("missing change signal")
		}
	}
	require.Equal(t, []string{"orch-1", "orch-2"}, takeFirst())
	require.Equal(t, []string{"orch-1", "orch-2"}, takeSecond())
	require.Empty(t, svc.ChatFaults())
	faults, hints := svc.InspectLiveSessions()
	require.Empty(t, faults)
	require.Empty(t, hints)
}
