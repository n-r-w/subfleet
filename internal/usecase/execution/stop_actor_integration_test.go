//go:build integration

package execution

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// StopWithBufferedCommand forces the Stop arm of the pump with both channels ready.
func StopWithBufferedCommand(t *testing.T, s *Service, opened chat.Receipt, command, stop chat.Intent, result error) {
	t.Helper()
	ctx := t.Context()
	// Arrange an idle actor advertising a standalone command.
	var a chatActor
	a.manager, a.id, a.epoch = s, opened.TaskID, opened.Epoch
	a.jobs, a.stop, a.done = make(chan chatJob, 1), make(chan stopRequest, 1), make(chan struct{})
	a.proof.Retire = func() {}
	s.managed.handles[a.id] = &a
	const name = "/review"
	require.NoError(t, a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		c := change(r)
		c.FinishOpen = chat.Done
		c.Record.State.Status = chat.Ready
		c.Record.State.Controls.Capabilities.Revision = 1
		c.Record.State.Controls.Capabilities.Commands = []chat.Command{
			{Name: name, Kind: chat.Standalone, Description: "", Source: "extension"},
		}
		return c, nil
	}))
	var req chat.Request
	req.Command, req.Text, req.Epoch, req.CapabilityRevision = name, name, a.epoch, 1
	_, err := s.CommandChat(ctx, command, req)
	require.NoError(t, err)
	require.NoError(t, a.apply(ctx, observeChat))
	a.busy = true
	_, a.cancelWork = context.WithCancel(ctx)

	// Act after the fence commits, before the actor receives the interrupt.
	scope, err := s.InspectBranch(ctx, branch.Target{
		Task:    a.id,
		Session: "",
	})
	require.NoError(t, err)
	_, admitted, err := s.Fence(ctx, stop, scope)
	require.NoError(t, err)
	require.Len(t, admitted.Members, 1)
	a.jobs <- chatJob{
		model:    "",
		compact:  "",
		action:   command.ID,
		attempt:  0,
		settings: 0,
		refresh:  false,
		handle:   nil,
		err:      result,
	}
	s.InterruptMember(ctx, admitted.Members[0])
	request := <-a.stop
	a.handleStop(ctx, request)
	a.release(ctx)
	close(a.done)
	s.actors.Wait()
}
