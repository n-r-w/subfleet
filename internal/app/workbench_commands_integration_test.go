//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// checkCommands verifies quiet capability replacement and explicit command routing without ordinary acceptance.
func checkCommands(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	open fixtureOpen,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange a quiet session advertising a previously reserved name and features its handle cannot implement.
	before := snapshot()
	event := advertiseCommands(t, ctx, open)
	// Act with a delayed replacement.
	event.Capabilities.Revision = 1
	event.Capabilities.Commands = nil
	require.NoError(t, event.Publish(ctx, open.events))
	// Assert neither a stale update nor an unimplemented capability becomes actionable.
	view := snapshot()
	require.Equal(t, before.Cursor, view.Cursor)
	require.False(t, view.Chat.Controls.Steer)
	require.False(t, view.Chat.Controls.Compact)
	require.False(t, view.Chat.Controls.CanCompact)
	require.Empty(t, view.Chat.Controls.Models)
	// Assert suppressing an unavailable picker does not discard the current model's input support.
	require.NotNil(t, view.Chat.Controls.Images)
	require.Nil(t, view.Chat.Controls.SteerImages)
	require.Equal(t, []operator.WebNativeCommand{
		{Name: "/new", Source: "peer", Kind: operator.WebNativeCommandKindStandalone, Description: ""},
		{Name: "/ping", Source: "peer", Kind: operator.WebNativeCommandKindStandalone, Description: ""},
	}, view.Chat.Controls.Commands)
	b := operator.WebMessage{
		Binding:            nil,
		OperationId:        "native-unknown",
		Text:               "/unknown",
		Epoch:              &view.Chat.Epoch,
		CapabilityRevision: new(int64(2)),
		Command:            new("/unknown"),
		SteerAttempt:       nil,
	}
	send := func() *operator.SendMessageResponse {
		v, e := upload.SendMessage(ctx, t, c, id, b)
		require.NoError(t, e)
		return v
	}
	// Act with an unadvertised command and assert it conflicts.
	require.NotNil(t, send().JSON409)
	// Act with an advertised former reserved name; reconcile via SSE even though no ordinary turn was created.
	b.OperationId = "native"
	b.Text = "/new foo"
	b.Command = new("/new")
	require.NotNil(t, send().JSON202)
	resp, reader := openSSEStream(t, ctx, open.request.DaemonURL+"/api/v1/web/stream?task="+id, "", nil)
	defer func() { _ = resp.Body.Close() }()
	requireSSEConnected(t, reader)
	for {
		frame := readSSEFrame(t, reader)
		if frame.event == "task_changed" && snapshot().Chat.CanSend {
			break
		}
	}
	// Assert replay is a receipt read and no prompt was accepted.
	replay := send()
	require.Equal(t, "completed", replay.JSON202.Disposition)
	require.Nil(t, snapshot().Chat.AttemptId)
}

// checkReleasedControls verifies that Send eligibility does not authorize live commands.
func checkReleasedControls(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	epoch int64,
	revision string,
	prior operator.WebTaskWorkflow,
) {
	t.Helper()
	// Act with a confirmed replacement, a stale snapshot and a live-only command.
	workflow, err := c.SelectWorkflowWithResponse(ctx, id, operator.WebWorkflowChoice{
		OperationId:     "switch",
		Workflow:        "build",
		CatalogRevision: revision,
		RunId:           &prior.RunId,
		Revision:        &prior.Revision,
	})
	require.NoError(t, err)
	choice := operator.WebSettings{
		OperationId:        "settings",
		Epoch:              epoch,
		CapabilityRevision: 1,
		Revision:           0,
		Model:              "vision",
		Thinking:           "",
	}
	settings, err := c.ChangeSettingsWithResponse(ctx, id, choice)
	require.NoError(t, err)
	native, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
		Binding:            nil,
		OperationId:        "native",
		Text:               "/ping",
		Epoch:              &epoch,
		CapabilityRevision: new(int64(1)),
		Command:            new("/ping"),
		SteerAttempt:       nil,
	})
	require.NoError(t, err)
	// Assert live-only commands and stale catalog revisions still conflict.
	require.NotNil(t, workflow.JSON202, string(workflow.Body))
	require.NotNil(t, settings.JSON409, string(settings.Body))
	require.NotNil(t, native.JSON409)

	// Act against the retained catalog.
	choice.CapabilityRevision = 2
	saved, err := c.ChangeSettingsWithResponse(ctx, id, choice)
	// Assert the next turn can use the durable choice.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	require.Equal(t, new(int64(1)), saved.JSON202.Revision)
}

// publishModel reports image support before readiness: zero is unsupported, and a negative count is unbounded.
func publishModel(t *testing.T, ctx context.Context, open fixtureOpen, revision int64, model string, count int32) {
	t.Helper()
	limits := chat.ImageLimits{}
	if count != 0 {
		limits = chat.ImageLimits{
			Supported:     true,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		}
		if count > 0 {
			limits.MaxPerMessage = mo.Some(count)
		}
	}
	changed := uc.NewBarrierEvent(uc.CapabilitiesChanged, open.request.Request.Epoch)
	changed.Capabilities = chat.Capabilities{
		Compact:     false,
		Revision:    revision,
		SteerImages: false,
		Images:      map[string]chat.ImageLimits{model: limits},
		Steer:       false,
		Effective: mo.Some(chat.Selection{
			Model:    model,
			Thinking: "",
		}),
		Models:          []chat.Model{{Name: model, Thinking: nil, ModelOnly: true}},
		Commands:        nil,
		CommandsPending: false,
		Provisional:     false,
		ImageKnown:      true,
	}
	require.NoError(t, changed.Publish(ctx, open.events))
}

func advertiseCommands(t *testing.T, ctx context.Context, open fixtureOpen) uc.DriverEvent {
	t.Helper()
	event := uc.NewBarrierEvent(uc.CapabilitiesChanged, open.request.Request.Epoch)
	event.Capabilities = chat.Capabilities{
		Compact:     true,
		Revision:    2,
		SteerImages: false,
		Images: map[string]chat.ImageLimits{
			"unavailable": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
		},
		Steer: true,
		Effective: mo.Some(chat.Selection{
			Model:    "unavailable",
			Thinking: "",
		}),
		Models:          []chat.Model{{Name: "unavailable", Thinking: nil, ModelOnly: true}},
		CommandsPending: false,
		Commands: []chat.Command{
			{Name: "/new", Kind: chat.Standalone, Description: "", Source: "peer"},
			{Name: "/ping", Kind: chat.Standalone, Description: "", Source: "peer"},
		},
		Provisional: false,
		ImageKnown:  true,
	}
	require.NoError(t, event.Publish(ctx, open.events))
	return event
}

// startSlowCommand waits for the native operation to enter the fixture, not just for admission.
func startSlowCommand(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	open fixtureOpen,
	epoch int64,
) {
	t.Helper()
	advertiseCommands(t, ctx, open)
	r, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
		Binding:            nil,
		OperationId:        "slow",
		Text:               "/ping slow",
		Epoch:              &epoch,
		CapabilityRevision: new(int64(2)),
		Command:            new("/ping"),
		SteerAttempt:       nil,
	})
	require.NoError(t, err)
	require.NotNil(t, r.JSON202, string(r.Body))
	select {
	case <-open.commandStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
