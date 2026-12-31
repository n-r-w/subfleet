//go:build integration

package main

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

func piRPCFixture(t *testing.T, dir string) string {
	t.Helper()
	peer, err := filepath.Abs("testdata/managed_pi.mjs")
	require.NoError(t, err)
	bin := filepath.Join(dir, "pi-rpc")
	require.NoError(t, os.WriteFile(bin, fmt.Appendf(nil, `#!/bin/sh
if [ "$1" = --version ]; then
  case "$SCENARIO" in
    resume) echo 1.7.0 ;;
    clamp) echo 1.11.0 ;;
    *) echo 1.10.0 ;;
  esac
  exit
fi
exec node %q "$@"
`, peer), 0o700))
	return bin
}

// TestManagedPiInterrupt verifies clear-before-abort and attempt-scoped output during the interrupt drain.
func TestManagedPiInterrupt(t *testing.T) {
	t.Parallel()
	// Arrange a real binding and observe barriers at the driver boundary, independently of Fleet admission.
	ctx, cancel := context.WithTimeout(t.Context(), managedScenarioTimeout)
	t.Cleanup(cancel)
	dir := t.TempDir()
	cfg := managedConfig(t, dir)
	rt := newManagedRuntime(t, ctx, cfg)
	owner := reserveManaged(t, rt.db, dir)
	_, proof := openManaged(t, rt, owner)
	backend := cfg.Backends["fixture"]
	backend.Bin = piRPCFixture(t, dir)
	backend.ExtraArgs = []string{"--provider", "local", "--model", "fixture", "--thinking", "high"}
	backend.Env = map[string]string{"SCENARIO": "interrupt"}
	backend.Settings = fmt.Appendf(nil, `{"session_dir":%q}`, dir)
	driver := pi.New()
	prepared, err := driver.PrepareManaged(ctx, uc.ManagedSettings{
		Choice:         config.ManagedOrchestrator{},
		Backend:        backend,
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}, dir)
	require.NoError(t, err)
	events := make(chan uc.DriverEvent)
	barriers := make(chan uc.DriverEvent, 8)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-events:
				barriers <- event
				if event.Ack != nil {
					event.Ack <- nil
				}
			}
		}
	}()
	open := uc.ManagedOpen{
		Request: uc.LaunchRequest{
			ID:           owner,
			PhysicalCWD:  dir,
			Agent:        "",
			Depth:        0,
			Epoch:        1,
			AttemptID:    0,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		DaemonURL:      rt.url,
		Proof:          proof.Proof,
		RetryProof:     proof.RetryProof,
		ListedTools:    proof.ListedTools,
		Guidance:       "initial",
		LaunchOverride: mo.None[chat.Selection](),
	}
	// Act with each missing bridge prerequisite before opening the real handle.
	for _, omit := range []func(*uc.ManagedOpen){
		func(o *uc.ManagedOpen) { o.Proof = "" },
		func(o *uc.ManagedOpen) { o.DaemonURL = "" },
		func(o *uc.ManagedOpen) { o.ListedTools = nil },
		func(o *uc.ManagedOpen) { o.Guidance = "" },
	} {
		incomplete := open
		omit(&incomplete)
		invalid, openErr := driver.OpenManaged(ctx, prepared, incomplete, events)
		// Assert the driver never crossed the process startup barrier.
		require.Error(t, openErr)
		require.Nil(t, invalid)
		require.Empty(t, barriers)
	}
	h, err := driver.OpenManaged(ctx, prepared, open, events)
	require.NoError(t, err)
	defer func() { require.NoError(t, h.Close()) }()
	// Act by interrupting after the started response but before a final assistant message.
	require.NoError(
		t,
		h.Submit(ctx, uc.Input{
			Trailing:  nil,
			AttemptID: 42,
			Text:      "  hello\n",
			Context:   "updated",
			Images:    nil,
		}, false),
	)

	// Assert the fresh ID is only provisional at the input barrier, and final output retains the attempt.
	require.Len(t, barriers, 4)
	require.Equal(t, uc.PrepareEffect, (<-barriers).Kind)
	caps := <-barriers
	require.Equal(t, uc.CapabilitiesChanged, caps.Kind)
	intent := <-barriers
	require.Equal(t, uc.GuidedInputSent, intent.Kind)
	require.NotEmpty(t, intent.BackendID.OrEmpty())
	require.Equal(t, uc.TurnAccepted, (<-barriers).Kind)
	// Act by stopping an unacknowledged steering write after Pi reports tool progress.
	steerer, ok := h.(uc.ManagedSteerer)
	require.True(t, ok)
	action := chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "stop-steer",
		Kind:               chat.Steer,
		Text:               "wait",
		AttemptID:          42,
		CapabilityRevision: caps.Capabilities.Revision,
	}
	// Assert a stale binding is refused before the write barrier.
	stale := action
	stale.CapabilityRevision++
	require.ErrorIs(t, steerer.Steer(ctx, stale, nil), uc.ErrStaleHandle)
	require.Empty(t, barriers)
	// Act while the peer reports an occupied queue on the first read, then drains it.
	work, stop := context.WithCancel(ctx)
	defer stop()
	result := make(chan error, 1)
	go func() { result <- steerer.Steer(work, action, nil) }()
	readEvent := func() uc.DriverEvent {
		t.Helper()
		select {
		case event := <-barriers:
			return event
		case err := <-result:
			t.Fatalf("steer returned before progress: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return uc.DriverEvent{}
	}
	effect := readEvent()
	require.Equal(t, uc.TurnEffect, effect.Kind)
	require.Equal(t, action.ID, effect.ItemID)
	require.Equal(t, action.AttemptID, effect.AttemptID)
	require.Equal(t, uc.Output, readEvent().Kind)
	stop()
	drained, err := h.Interrupt(ctx)
	// Assert cancellation cannot steal the abort reply or manufacture delivery.
	require.NoError(t, err)
	require.ErrorIs(t, <-result, context.Canceled)
	require.Empty(t, barriers)
	require.Len(t, drained, 2)
	require.Equal(t, uc.TargetClosed, drained[1].Kind)
	require.EqualValues(t, 42, drained[1].AttemptID)
	require.EqualValues(t, 42, drained[0].AttemptID)
	require.Equal(t, "partial", drained[0].Progress.OrEmpty().Text)
}

// TestWorkbenchPi uses an RPC peer to run the launch extension, stdio bridge and daemon together.
func TestWorkbenchPi(t *testing.T) {
	t.Parallel()
	// Act and assert each scenario against its own daemon and native peer.
	for _, scenario := range []string{
		"resume", "alias", "inline", "inline-switch", "missing", "inventory", "extra-tool", "nonce", "refused", "handled",
		"steering", "queued", "unknown", "failed", "startup-close", "shortened",
		"interrupt", "clamp", "aborted", "question", "changed-command", "extension-error", "image-limit", "unavailable",
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			checkWorkbenchPi(t, scenario)
		})
	}
}

// piImageOmission is the native notice emitted when the peer drops an attachment.
const piImageOmission = "[Image omitted: could not be converted to a supported inline image format.]"

// checkPiSteering exercises successive actions during a tool call and a settlement racing the last insertion.
func checkPiSteering(t *testing.T, ctx context.Context, client *operator.ClientWithResponses, id string,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange one active attempt with the effective model's image budget.
	var view *operator.WebTaskResponse
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		current, err := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(check, err)
		view = current.JSON200
		require.True(check, view.Chat.Controls.CanSteer)
	}, 20*time.Second, 10*time.Millisecond)
	small := [][]byte{screenshot(t, "png")}
	for _, step := range []struct {
		op, text, want string
		parts          [][]byte
	}{
		{"refuse", "refuse", "failed", nil},
		{"handled", "handled", "failed", nil},
		{"text", "correction", "completed", nil},
		{"wide", "check", "completed", [][]byte{wideSteeringScreenshot}},
		{"converted", "convert", "completed", [][]byte{[]byte(fixtureSVG)}},
		{"omitted", "inspect", "uncertain", [][]byte{tallSteeringScreenshot, []byte(fixtureSVG)}},
		{"wrong", "same", "uncertain", small},
		{"both", "same", "completed", small},
		{"image", "", "completed", small},
		{"late", "late", "uncertain", nil},
	} {
		// Act with a distinct operation against the original attempt.
		sent, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
			Binding:            nil,
			OperationId:        step.op,
			Text:               step.text,
			Command:            nil,
			Epoch:              &view.Chat.Epoch,
			CapabilityRevision: &view.Chat.Controls.CapabilityRevision,
			SteerAttempt:       view.Chat.AttemptId,
		}, step.parts...)
		require.NoError(t, err)
		require.NotNil(t, sent.JSON202, string(sent.Body))
		// Assert only confirmed consumption completes an operation.
		require.EventuallyWithT(t, func(check *assert.CollectT) {
			result, e := client.GetOperationWithResponse(ctx, step.op)
			require.NoError(check, e)
			require.NotNil(check, result.JSON200)
			require.Equal(check, step.want, result.JSON200.Disposition)
			if step.op == "omitted" {
				require.Equal(check, new(piImageOmission), result.JSON200.Error)
			}
		}, 20*time.Second, 10*time.Millisecond)
	}
	// Act with a stale attempt after settlement and before the next ordinary turn.
	stale, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
		Binding:            nil,
		OperationId:        "stale",
		Text:               "late",
		Command:            nil,
		Epoch:              &view.Chat.Epoch,
		CapabilityRevision: &view.Chat.Controls.CapabilityRevision,
		SteerAttempt:       view.Chat.AttemptId,
	})
	// Assert a stale request cannot become an ordinary prompt.
	require.NoError(t, err)
	require.NotNil(t, stale.JSON409, string(stale.Body))
	// Act by submitting a skill with images on the same live peer.
	next, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
		Binding: &operator.WebPromptBinding{
			Epoch:              view.Chat.Epoch,
			CapabilityRevision: view.Chat.Controls.CapabilityRevision,
			Token:              "/skill:review",
			Kind:               operator.WebPromptBindingKindPromptBound,
		},
		OperationId:        "next",
		Text:               "/skill:review inspect",
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		SteerAttempt:       nil,
	}, small[0], []byte(fixtureSVG))
	require.NoError(t, err)
	require.NotNil(t, next.JSON202, string(next.Body))
	// Assert the same peer completed the skill and both attempts persisted their own diagnostics.
	final := snapshot()
	if final.Chat.Error != nil {
		t.Fatal(*final.Chat.Error)
	}
	require.Equal(t, "completed", string(*final.Chat.Outcome))
	require.EqualValues(t, 2, *final.Chat.AttemptId)
	require.Equal(t, view.Chat.Epoch, final.Chat.Epoch)
	var counts []int
	var omissions []int64
	var firstImages []operator.WebImage
	for _, item := range final.Timeline {
		if item.Kind == "ordinary_posted" && item.Outgoing.AttemptId == *view.Chat.AttemptId {
			firstImages = item.Outgoing.Images
		}
		if item.Kind == "diagnostic" && item.Chat != nil && item.Chat.Text != nil &&
			*item.Chat.Text == piImageOmission {
			omissions = append(omissions, item.Chat.AttemptId)
		}
		if item.Kind == "steer_posted" && item.Outgoing.Exception == nil {
			require.NotNil(t, item.Outgoing)
			require.Equal(t, *view.Chat.AttemptId, item.Outgoing.AttemptId)
			counts = append(counts, len(item.Outgoing.Images))
		}
	}
	require.Equal(t, []int{0, 1, 1, 1, 1}, counts)
	require.Equal(t, []int64{1, 2}, omissions)
	first, err := client.GetOperationWithResponse(ctx, "send")
	require.NoError(t, err)
	require.NotNil(t, first.JSON200)
	require.Equal(t, "completed", first.JSON200.Disposition)
	require.NotNil(t, firstImages)
	require.Len(t, firstImages, 5)
	verifyPart(t, ctx, client, id, firstImages[4].Id, []byte(fixtureSVG))
}

// checkWorkbenchPi runs a Pi scenario against an isolated daemon and peer.
func checkWorkbenchPi(t *testing.T, scenario string) {
	t.Helper()
	// Arrange a real Workbench stack with an isolated native directory, provider and workflow.
	dir := t.TempDir()
	stateSeed.Copy(t, dir)
	flows, _ := managedFixtures(t, dir)
	bin := piRPCFixture(t, dir)
	path := filepath.Join(dir, "config.yaml")
	selector, extra := "model: fixture, thinking: high,", "--provider, local"
	nextModel := "local/next"
	switch scenario {
	case "alias":
		selector, extra = "", "--model, local/fixture, --thinking, high"
	case "inline":
		selector, extra = "", "--model, local/fixture, --api-key, dummy, --thinking, high"
	case "inline-switch":
		extra += ", --api-key, dummy"
		nextModel = "other/next"
	}
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `workflows_dir: %q
server: {state_dir: %q, port: 0}
backends:
  root:
    type: pi
    bin: %q
    session_dir: %q
    extra_args: [%s, --append-system-prompt, --fork, -n, "--", --system-prompt, --provider]
    env: {SCENARIO: %q, SUBFLEET_SESSION_ID: sf-99}
orchestrator:
  workflows: [review]
  managed: {coding: {backend: root, %s instructions: Shared}}
`, flows, dir, bin, dir, extra, scenario, selector), 0o600))
	load := func() (config.Config, error) { return app.LoadConfig(path) }
	ctx, cancel := context.WithTimeout(t.Context(), managedScenarioTimeout)
	defer cancel()
	var client, local *operator.ClientWithResponses
	start := func() func() {
		cfg, e := load()
		require.NoError(t, e)
		if scenario == "interrupt" {
			cfg.Web = config.WebConfig{
				Host: "0.0.0.0",
				Port: mo.Some(0),
			}
		}
		startup, cancelStartup := context.WithTimeout(ctx, managedOperationTimeout)
		defer cancelStartup()
		d, e := app.New(startup, cfg, load, new(slog.LevelVar), "test")
		require.NoError(t, e)
		serving, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- d.Serve(serving) }()
		local, e = managedOperatorClient("http://" + d.Addr())
		require.NoError(t, e)
		client = local
		if scenario == "interrupt" {
			// Arrange a browser on the dedicated LAN listener; the injected MCP bridge stays local.
			_, port, err := net.SplitHostPort(d.WebAddr())
			require.NoError(t, err)
			client, err = managedOperatorClient("http://"+net.JoinHostPort(config.Loopback, port),
				operator.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
					req.Host = net.JoinHostPort("192.168.1.42", port)
					req.Header.Set("Origin", "http://"+req.Host)
					return ctx.Err()
				}))
			require.NoError(t, err)
		}
		return func() { stop(); require.NoError(t, <-done) }
	}
	stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	// Act by opening without input. Both the SDK and the extension must confirm the same inventory.
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, options.JSON200, string(options.Body))
	created, err := client.CreateTaskWithResponse(ctx, operator.WebCreateTask{
		WorktreeId:    nil,
		OperationId:   "launch",
		Configuration: "coding",
		Cwd:           dir,
		PhysicalCwd:   dir,
		Revision:      options.JSON200.Revision,
		Workflow:      new("review"),
		Model:         nil,
		Thinking:      nil,
	})
	require.NoError(t, err)
	require.NotNil(t, created.JSON202, string(created.Body))
	id := created.JSON202.TaskId
	snapshot := func() *operator.WebTaskResponse {
		stream, e := client.GetWebStream(ctx, &operator.GetWebStreamParams{
			Monitor:     nil,
			MonitorOnly: nil,
			Task:        &id,
			AfterSeq:    new(int64),
			Session:     nil,
			LastEventID: nil,
			TaskDigest:  nil,
			FleetCut:    nil,
			OutcomesCut: nil,
		})
		require.NoError(t, e)
		defer func() { _ = stream.Body.Close() }()
		scanner := bufio.NewScanner(stream.Body)
		for scanner.Scan() {
			if scanner.Text() != "event: task_changed" {
				continue
			}
			response, getErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
			require.NoError(t, getErr)
			require.NotNil(t, response.JSON200)
			v := response.JSON200.Chat
			if v.Status != "working" && v.Status != "starting" &&
				(v.Controls == nil || v.Controls.ActiveOperation == nil) {
				return response.JSON200
			}
		}
		t.Fatalf("no task update: %v", scanner.Err())
		return nil
	}
	view := snapshot()
	// Assert a wrong inventory, foreign readiness or interactive request fails before Send.
	if reason, ok := map[string]string{
		"inventory": "workflow_find", "extra-tool": "mcp__subfleet__extra__init", "nonce": "nonce", "question": "confirm",
		"extension-error": "bootstrap failed", "unavailable": "local/fixture", "startup-close": "fixture runtime failed",
	}[scenario]; ok {
		require.Equal(t, "failed", view.Chat.Status)
		require.NotNil(t, view.Chat.Error)
		require.Contains(t, *view.Chat.Error, reason)
		if scenario == "startup-close" {
			require.Contains(t, *view.Chat.Error, "agent/mcp.json: invalid JSON")
			require.NotContains(t, *view.Chat.Error, "CONFIG_CAN")
		}
		// Assert qualification, fatal extension and process-loss paths retain both notices.
		switch scenario {
		case "inventory", "startup-close", "extension-error":
			require.Contains(t, *view.Chat.Error, "fixture connection refused: HTTP 401")
			require.NotContains(t, *view.Chat.Error, "test-canary")
			require.Contains(t, *view.Chat.Error, "fixture runtime failed: [redacted]")
		}
		return
	}
	if view.Chat.Error != nil {
		t.Fatal(*view.Chat.Error)
	}
	require.True(t, view.Chat.CanSend)
	c := view.Chat.Controls
	require.True(t, c.Steer)
	require.NotNil(t, c.SteerImages)
	require.Equal(t, "local/fixture", c.Effective.Model)
	require.Equal(t, "high", c.Effective.Thinking)
	require.Len(t, c.Models, 2)
	require.Equal(t, nextModel, c.Models[1].Model)
	require.Contains(t, c.Models[1].Thinking, "low")
	// Assert the notification-only /mcp status command is absent while advertised extensions and skills remain available.
	require.Equal(t, []operator.WebNativeCommand{
		{Name: "/fixture", Source: "extension", Kind: operator.WebNativeCommandKindStandalone, Description: ""},
		{Name: "/skill:review", Source: "skill", Kind: operator.WebNativeCommandKindPromptBound, Description: ""},
		{Name: "/stop", Source: "extension", Kind: operator.WebNativeCommandKindStandalone, Description: ""},
	}, c.Commands)
	require.NotNil(t, c.Images)
	imageTurn := scenario == "resume" || scenario == "inline-switch" || scenario == "clamp"
	if imageTurn || scenario == "changed-command" {
		// Act on an extension command without sending a task or consuming workflow guidance.
		sent, e := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
			Binding:            nil,
			OperationId:        "command",
			Command:            new("/fixture"),
			Text:               "/fixture",
			Epoch:              &view.Chat.Epoch,
			CapabilityRevision: &c.CapabilityRevision,
			SteerAttempt:       nil,
		})
		require.NoError(t, e)
		require.NotNil(t, sent.JSON202, string(sent.Body))
		view = snapshot()
		receipt, e := client.GetOperationWithResponse(ctx, "command")
		require.NoError(t, e)
		// Assert replacing a command with a same-name template cannot start an untracked turn.
		if scenario == "changed-command" {
			require.Equal(t, "failed", receipt.JSON200.Disposition)
			require.True(t, view.Chat.CanSend)
			require.Equal(t, c.Commands[1:], view.Chat.Controls.Commands)
			return
		}
		require.Equal(t, "completed", receipt.JSON200.Disposition)
		require.Nil(t, view.Chat.Delivery)
		// Act by selecting a different model and thinking pair before an image-only turn.
		c = view.Chat.Controls
		selected, e := client.ChangeSettingsWithResponse(ctx, id, operator.WebSettings{
			OperationId:        "settings",
			Epoch:              view.Chat.Epoch,
			CapabilityRevision: c.CapabilityRevision,
			Revision:           c.SettingsRevision,
			Model:              nextModel,
			Thinking:           "low",
		})
		require.NoError(t, e)
		require.NotNil(t, selected.JSON202, string(selected.Body))
		// Assert the desired model's stricter request count applies before dispatch.
		next := snapshot().Chat.Controls
		require.True(t, next.Pending)
		require.NotNil(t, next.Images)
		require.Equal(t, new(int32(20)), next.Images.MaxPerMessage)
		require.Equal(t, new(int32(1)), next.Images.MaxPerRequest)
	}
	// Act with a single ordinary attempt. No preflight or command may have produced a user message.
	var images [][]byte
	message := operator.WebMessage{
		Binding:            nil,
		OperationId:        "send",
		Text:               "  hello\n",
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		SteerAttempt:       nil,
	}
	if scenario == "steering" {
		// Assert the live image caps before sending more than four attachments.
		require.Equal(t, new(int32(20)), c.Images.MaxPerMessage)
		require.Equal(t, new(int32(30)), c.Images.MaxPerRequest)
		pngFile := screenshot(t, "png")
		images = [][]byte{pngFile, pngFile, pngFile, pngFile, []byte(fixtureSVG)}
	} else if scenario == "image-limit" {
		images = append(images, screenshot(t, "png"), screenshot(t, "jpeg"))
	} else if scenario == "resume" {
		// Act with two valid images, then retry with one using the same operation ID.
		over, e := upload.SendMessage(ctx, t, client, id, message, screenshot(t, "png"), screenshot(t, "jpeg"))
		require.NoError(t, e)
		// Assert the over-limit request received no durable receipt.
		require.NotNil(t, over.JSON409, string(over.Body))
		problem, e := over.JSON409.AsWebCommandError()
		require.NoError(t, e)
		require.Equal(t, new("images"), problem.Field)
		missing, e := client.GetOperationWithResponse(ctx, message.OperationId)
		require.NoError(t, e)
		require.NotNil(t, missing.JSON404)
	}
	if imageTurn {
		message.Text = ""
		images = append(images, screenshot(t, "png"))
	}
	sent, err := upload.SendMessage(ctx, t, client, id, message, images...)
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	if scenario == "steering" {
		checkPiSteering(t, ctx, client, id, snapshot)
		return
	}
	if scenario == "interrupt" {
		// Arrange an acknowledged turn held open by the native peer.
		require.EventuallyWithT(t, func(check *assert.CollectT) {
			current, e := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
			require.NoError(check, e)
			require.NotNil(check, current.JSON200.Chat.Delivery)
			require.Equal(check, "acknowledged", *current.JSON200.Chat.Delivery)
		}, 20*time.Second, 10*time.Millisecond)
		// Act on the LAN while the first turn is active, then review the stop scope.
		image := screenshot(t, "png")
		follow := operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "follow-up",
			Text:        "Review this",
		}
		over, e := upload.QueueMessage(ctx, t, client, id, follow, image, image)
		require.NoError(t, e)
		// Assert the same per-message ceiling applies before enqueueing, without consuming the ID.
		require.NotNil(t, over.JSON409, string(over.Body))
		problem, e := over.JSON409.AsWebCommandError()
		require.NoError(t, e)
		require.Equal(t, new("images"), problem.Field)
		queued, e := upload.QueueMessage(ctx, t, client, id, follow, image)
		require.NoError(t, e)
		require.NotNil(t, queued.JSON202, string(queued.Body))
		review, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		require.NotNil(t, review.JSON200)
		request := operator.WebStop{
			OperationId: "interrupt",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  review.JSON200.ScopeToken,
		}
		// Act from another origin with the same valid payload.
		blocked, e := client.StopWorkWithResponse(ctx, request, func(ctx context.Context, req *http.Request) error {
			req.Header.Set("Origin", "http://other.example")
			return ctx.Err()
		})
		require.NoError(t, e)
		// Assert rejection precedes durable admission, even with a current scope.
		require.Equal(t, http.StatusForbidden, blocked.StatusCode())
		missing, e := local.GetOperationWithResponse(ctx, request.OperationId)
		require.NoError(t, e)
		require.NotNil(t, missing.JSON404)

		// Act from the Workbench origin, without credentials.
		stopped, e := client.StopWorkWithResponse(ctx, request)
		require.NoError(t, e)
		require.NotNil(t, stopped.JSON202, string(stopped.Body))
		// Assert the native abort drain preserves operator attribution.
		view = snapshot()
		require.NotNil(t, view.Chat.StoppedBy)
		require.Equal(t, "user", *view.Chat.StoppedBy)
		require.Equal(t, operator.WebSessionOutcomeStopped, *view.Chat.Outcome)
		// Act by returning to the same task from the primary listener.
		host, e := local.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, e)
		require.NotNil(t, host.JSON200)
		// Assert the workflow, stop outcome and paused attachment survive the switch.
		require.Len(t, view.Workflows, 1)
		require.Equal(t, view.Workflows, host.JSON200.Workflows)
		require.Equal(t, view.Chat.Outcome, host.JSON200.Chat.Outcome)
		require.Equal(t, view.Chat.StoppedBy, host.JSON200.Chat.StoppedBy)
		controls := host.JSON200.Chat.Controls
		require.True(t, controls.Paused)
		require.Len(t, controls.Queue, 1)
		item := controls.Queue[0]
		require.Equal(t, *queued.JSON202.ItemId, item.Id)
		require.Len(t, item.Images, 1)
		verifyPart(t, ctx, local, id, item.Images[0].Id, image)
		return
	}
	view = snapshot()
	// Assert pre-write selection/image rejections return unsent prompts to the paused queue cleanly,
	// while native post-preflight refusals and starts remain distinct on Delivery.
	switch scenario {
	case "clamp":
		require.Nil(t, view.Chat.Delivery)
		require.Nil(t, view.Chat.Error)
		require.True(t, view.Chat.CanSend)
		require.True(t, view.Chat.Controls.Pending)
		require.True(t, view.Chat.Controls.Paused)
		require.NotNil(t, view.Chat.Controls.Hold)
		require.Equal(t, operator.Selection, view.Chat.Controls.Hold.Kind)
		require.Equal(t, "high", view.Chat.Controls.Effective.Thinking)
		require.Equal(t, "local/next", view.Chat.Controls.Effective.Model)
		require.Len(t, view.Chat.Controls.Queue, 1)
		require.Len(t, view.Chat.Controls.Queue[0].Images, 1)
		return
	case "image-limit":
		// Assert a count-only change at preflight is published and the unsent prompt is held cleanly in the queue.
		require.Nil(t, view.Chat.Delivery)
		require.Nil(t, view.Chat.Error)
		require.True(t, view.Chat.CanSend)
		require.Greater(t, view.Chat.Controls.CapabilityRevision, c.CapabilityRevision)
		require.NotNil(t, view.Chat.Controls.Images)
		require.Equal(t, new(int32(1)), view.Chat.Controls.Images.MaxPerMessage)
		require.True(t, view.Chat.Controls.Paused)
		require.NotNil(t, view.Chat.Controls.Hold)
		require.Equal(t, operator.ImageLimit, view.Chat.Controls.Hold.Kind)
		require.Len(t, view.Chat.Controls.Queue, 1)
		require.Len(t, view.Chat.Controls.Queue[0].Images, 2)
		return
	case "refused", "handled":
		require.NotNil(t, view.Chat.Delivery)
		require.Equal(t, "refused", *view.Chat.Delivery)
		require.True(t, view.Chat.CanSend)
		return
	case "queued", "unknown":
		require.NotNil(t, view.Chat.Delivery)
		require.Equal(t, "uncertain", *view.Chat.Delivery)
		require.False(t, view.Chat.CanSend)
		return
	case "failed", "aborted":
		require.NotNil(t, view.Chat.Delivery)
		require.Equal(t, "acknowledged", *view.Chat.Delivery)
		require.Equal(t, "failed", string(*view.Chat.Outcome))
		require.Contains(t, *view.Chat.Error, "native failure")
		return
	}
	require.NotNil(t, view.Chat.Delivery)
	if view.Chat.Error != nil {
		t.Fatal(*view.Chat.Error)
	}
	require.Equal(t, "completed", string(*view.Chat.Outcome))
	require.False(t, view.Chat.Controls.Pending)
	var finalID string
	var toolCall, toolResult bool
	var count int
	for _, event := range view.Timeline {
		if event.Kind == "ordinary_posted" {
			count++
			if imageTurn {
				require.NotEmpty(t, event.Outgoing.Images)
			} else {
				require.Equal(t, message.Text, event.Outgoing.Text)
			}
		}
		if event.Chat == nil {
			continue
		}
		if event.Kind == "tool_call" && event.Chat.Tool != nil && *event.Chat.Tool == "read" {
			toolCall = true
		}
		if event.Kind == "tool_result" && event.Chat.Text != nil &&
			*event.Chat.Text == "result" {
			toolResult = true
		}

		if event.Chat.Text == nil {
			continue
		}
		if event.Kind == "turn_finished" && *event.Chat.Text == "complete" {
			require.Empty(t, finalID)
			require.Nil(t, event.Chat.Delta)
			require.NotNil(t, event.EndCursor)
			require.Greater(t, *event.EndCursor, event.Cursor)
			finalID = event.Chat.ItemId
		}
	}
	require.True(t, toolCall && toolResult)
	// Assert the native result envelope is durable separately from the display text.
	db, err := sql.Open("sqlite", filepath.Join(dir, "subfleet.db"))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	var raw string
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT body FROM managed_events WHERE owner = ? AND kind = 'tool_result'", id).Scan(&raw))
	require.JSONEq(t, `{"content":[{"type":"text","text":"result"}]}`, raw)
	require.Equal(t, 1, count)
	var deltaID string
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT item_id FROM managed_events WHERE owner = ? AND kind = 'text' AND body = 'part' AND delta = 1", id).
		Scan(&deltaID))
	require.NotEmpty(t, finalID)
	require.Equal(t, deltaID, finalID)
	// Act after a daemon restart with a new bridge binding and the original native ID.
	stop()
	stop = nil
	stop = start()
	reopened, err := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "reopen"})
	require.NoError(t, err)
	require.NotNil(t, reopened.JSON202, string(reopened.Body))
	after := snapshot()
	// Assert an empty replacement cannot stand in for saved history.
	require.Equal(t, view.Workflows, after.Workflows)
	if scenario == "missing" {
		require.Equal(t, "failed", after.Chat.Status)
		require.Contains(t, *after.Chat.Error, "no loaded messages")
	} else {
		if after.Chat.Error != nil {
			t.Fatal(*after.Chat.Error)
		}
		require.True(t, after.Chat.CanSend)
		// Assert the native session kept the selection used for the last accepted task.
		require.Equal(t, view.Chat.Controls.Effective, after.Chat.Controls.Effective)
		// Act on the resumed handle. Confirm it runs just the next instruction, not the original task.
		message.OperationId, message.Text = "follow", "next"
		follow, e := upload.SendMessage(ctx, t, client, id, message)
		require.NoError(t, e)
		require.NotNil(t, follow.JSON202, string(follow.Body))
		last := snapshot()
		require.Equal(t, "completed", string(*last.Chat.Outcome))
		require.EqualValues(t, 2, *last.Chat.AttemptId)
	}
}
