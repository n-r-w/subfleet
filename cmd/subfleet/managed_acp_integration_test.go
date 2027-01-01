//go:build integration

package main

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// acpImageRefusal is the generic peer's native rejection diagnostic.
const acpImageRefusal = "This model rejects SVG attachments: use a raster image instead."

// TestWorkbenchACP drives a real managed launch, tool evidence and native continuation through the public API.
func TestWorkbenchACP(t *testing.T) {
	t.Parallel()
	// Act and assert each scenario against its own daemon and native peer.
	for _, scenario := range []string{
		"tool", "discovery", "disconnect", "refusal", "late-tool", "controls", "clamp", "load", "wrong-id",
		"approval", "empty", "limit", "missing-readback", "unsupported", "ignored",
		"generic-command-failure", "echo", "switch",
		"fixed", "generic-controls", "generic-approval", "generic-ignored", "generic-load", "generic-image-refusal",
		"steer", "startup-retry", "startup-late", "startup-listed", "startup-cancel", "startup-retry-timeout",
	} {
		t.Run(scenario, func(t *testing.T) { t.Parallel(); checkWorkbenchACP(t, scenario) })
	}
}

// checkGenericACPImageRefusal verifies a native rejection preserves the uploaded images and original diagnostic.
func checkGenericACPImageRefusal(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, id string,
	controls *operator.WebControls, msg operator.WebMessage, settled func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange five SVGs using the generic peer's image support without published limits.
	require.Equal(t, &operator.WebImageLimits{}, controls.Images)
	svg := []byte(fixtureSVG)
	// Act by sending the unchanged attachments to the native peer.
	sent, err := upload.SendMessage(ctx, t, client, id, msg, svg, svg, svg, svg, svg)
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	// Assert the native refusal is durable and does not discard the original attachments.
	v := settled()
	require.Equal(t, new("refused"), v.Chat.Delivery)
	require.True(t, v.Chat.CanSend)
	receipt, err := client.GetOperationWithResponse(ctx, msg.OperationId)
	require.NoError(t, err)
	require.NotNil(t, receipt.JSON200)
	require.Equal(t, "failed", receipt.JSON200.Disposition)
	require.NotNil(t, receipt.JSON200.Error)
	require.Contains(t, *receipt.JSON200.Error, acpImageRefusal)
	require.NotNil(t, receipt.JSON200.Images)
	require.Len(t, *receipt.JSON200.Images, 5)
	verifyPart(t, ctx, client, id, (*receipt.JSON200.Images)[0].Id, svg)
}

// requireACPOutcome asserts the settled turn outcome while surfacing chat error and delivery details on failure.
func requireACPOutcome(t *testing.T, v *operator.WebTaskResponse, expected string) {
	t.Helper()
	require.NotNil(t, v.Chat.Outcome, "error=%q delivery=%q", lo.FromPtr(v.Chat.Error), lo.FromPtr(v.Chat.Delivery))
	require.Equal(
		t,
		expected,
		string(*v.Chat.Outcome),
		"error=%q delivery=%q",
		lo.FromPtr(v.Chat.Error),
		lo.FromPtr(v.Chat.Delivery),
	)
}

// startACPDaemon bounds construction independently of the daemon's serving lifetime.
func startACPDaemon(t *testing.T, ctx context.Context, path string) (*operator.ClientWithResponses, func()) {
	t.Helper()
	load := func() (config.Config, error) { return app.LoadConfig(path) }
	cfg, err := load()
	require.NoError(t, err)
	startup, cancelStartup := context.WithTimeout(ctx, managedOperationTimeout)
	defer cancelStartup()
	daemon, err := app.New(startup, cfg, load, new(slog.LevelVar), "test")
	require.NoError(t, err)
	client, err := managedOperatorClient("http://" + daemon.Addr())
	require.NoError(t, err)
	serving, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(serving) }()
	return client, func() {
		cancel()
		require.NoError(t, <-done)
	}
}

// checkACPCommand exercises standalone ACP commands on generic profiles and prompt-bound skills on Antigravity ACP.
func checkACPCommand(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	id, scenario string,
	generic bool,
	v *operator.WebTaskResponse,
	msg operator.WebMessage,
	wait func(func(*operator.WebTaskResponse) bool) *operator.WebTaskResponse,
	settled func(*operator.WebTaskResponse) bool,
) (*operator.WebTaskResponse, bool) {
	t.Helper()
	c := v.Chat.Controls
	if generic {
		native := msg
		native.OperationId, native.Text, native.Command = "review", "/review", new("/review")
		native.Epoch, native.CapabilityRevision = &v.Chat.Epoch, &c.CapabilityRevision
		r, e := upload.SendMessage(ctx, t, client, id, native)
		require.NoError(t, e)
		require.NotNil(t, r.JSON202, string(r.Body))
		v = wait(settled)
		operation, e := client.GetOperationWithResponse(ctx, "review")
		require.NoError(t, e)
		if scenario == "command-failure" {
			require.Equal(t, "failed", operation.JSON200.Disposition)
			require.Nil(t, v.Chat.Delivery)
			return v, true
		}
		require.Equal(t, "completed", operation.JSON200.Disposition)
		require.Empty(t, v.Chat.Controls.Commands)
		require.Nil(t, v.Chat.Delivery)
		return v, false
	}
	require.Equal(t, operator.WebNativeCommandKindPromptBound, c.Commands[0].Kind)
	denied := msg
	denied.OperationId, denied.Text, denied.Command = "review-denied", "/review", new("/review")
	denied.Epoch, denied.CapabilityRevision = &v.Chat.Epoch, &c.CapabilityRevision
	rejected, e := upload.SendMessage(ctx, t, client, id, denied)
	require.NoError(t, e)
	require.NotNil(t, rejected.JSON409, string(rejected.Body))

	skill := msg
	skill.OperationId, skill.Text = "review", "/review"
	skill.Binding = &operator.WebPromptBinding{
		Token:              "/review",
		Kind:               operator.WebPromptBindingKindPromptBound,
		Epoch:              v.Chat.Epoch,
		CapabilityRevision: c.CapabilityRevision,
	}
	r, e := upload.SendMessage(ctx, t, client, id, skill)
	require.NoError(t, e)
	require.NotNil(t, r.JSON202, string(r.Body))
	v = wait(settled)
	requireACPOutcome(t, v, "completed")
	require.Empty(t, v.Chat.Controls.Commands)
	return v, false
}

func checkWorkflowSwitch(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, revision string,
	v *operator.WebTaskResponse, msg operator.WebMessage, snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	id := v.Task.Id
	// Act by replacing the workflow before the first turn and again on the same idle handle.
	run := v.Workflows[0]
	for i, name := range []string{"build", "review"} {
		selected, e := client.SelectWorkflowWithResponse(ctx, id, operator.WebWorkflowChoice{
			OperationId:     "select-" + name,
			Workflow:        name,
			CatalogRevision: revision,
			RunId:           &run.RunId,
			Revision:        &run.Revision,
		})
		require.NoError(t, e)
		require.NotNil(t, selected.JSON202, string(selected.Body))
		msg.OperationId = "send-" + name
		sent, e := upload.SendMessage(ctx, t, client, id, msg)
		require.NoError(t, e)
		require.NotNil(t, sent.JSON202, string(sent.Body))
		v = snapshot()
		// Assert the peer verified the active run on this turn, not a previous one.
		require.EqualValues(t, i+1, *v.Chat.AttemptId)
		requireACPOutcome(t, v, "completed")
		run.RunId = *selected.JSON202.RunId
		run.Revision = *selected.JSON202.Revision
	}
}

func checkACPSteer(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	id string,
	wait func(func(*operator.WebTaskResponse) bool) *operator.WebTaskResponse,
	settled func(*operator.WebTaskResponse) bool,
) {
	t.Helper()
	// Wait until the first turn is acknowledged and steering with images is enabled.
	v := wait(func(cur *operator.WebTaskResponse) bool {
		return cur.Chat.Status == "working" && cur.Chat.Controls.CanSteer &&
			cur.Chat.Controls.SteerImages != nil
	})
	steerMsg := operator.WebMessage{
		Binding:            nil,
		OperationId:        "steer",
		Text:               "steer now",
		Epoch:              &v.Chat.Epoch,
		CapabilityRevision: &v.Chat.Controls.CapabilityRevision,
		Command:            nil,
		SteerAttempt:       v.Chat.AttemptId,
	}
	steered, err := upload.SendMessage(ctx, t, client, id, steerMsg, screenshot(t, "png"))
	require.NoError(t, err)
	require.NotNil(t, steered.JSON202, string(steered.Body))
	v = wait(settled)
	op, err := client.GetOperationWithResponse(ctx, "steer")
	require.NoError(t, err)
	require.NotNil(t, op.JSON200)
	require.Equal(t, "completed", op.JSON200.Disposition)
	requireACPOutcome(t, v, "completed")
	var order []string
	for _, item := range v.Timeline {
		if item.Kind == "steer_posted" {
			require.Equal(t, "steer now", item.Outgoing.Text)
			require.Len(t, item.Outgoing.Images, 1)
			require.Nil(t, item.Outgoing.Exception)
			order = append(order, "steer:"+item.Outgoing.Text)
		}
		if item.Kind == "text" && item.Chat != nil && item.Chat.Text != nil {
			order = append(order, "text:"+*item.Chat.Text)
		}
	}
	require.Equal(t, []string{"text:working", "steer:steer now", "text:steered answer"}, order)
}

// checkACPHistory checks canonical block positions and the terminal answer replacement.
func checkACPHistory(t *testing.T, timeline []operator.WebTaskActivity) {
	t.Helper()
	// Assert each contiguous group of deltas owns one distinct, non-incremental history item.
	var blocks [][2]string
	seen := make(map[string]bool)
	for _, item := range timeline {
		if item.Chat == nil {
			continue
		}
		var value string
		switch item.Kind {
		case "text", "thinking", "turn_finished":
			if item.Chat.Text == nil {
				continue
			}
			require.Nil(t, item.Chat.Delta)
			value = *item.Chat.Text
			if item.Kind == "turn_finished" {
				require.NotNil(t, item.EndCursor)
				require.Greater(t, *item.EndCursor, item.Cursor)
			}
		case "tool_call":
			value = *item.Chat.Tool
		default:
			continue
		}
		key := item.Chat.ItemId
		require.NotEmpty(t, key)
		require.False(t, seen[key], "reused item for %s", value)
		seen[key] = true
		blocks = append(blocks, [2]string{item.Kind, value})
	}
	require.Equal(t, [][2]string{
		{"text", "partial"},
		{"tool_call", "read"},
		{"text", "after"},
		{"thinking", "planning"},
		{"text", "more"},
		{"thinking", "check"},
		{"text", "done"},
	}, blocks)
}

// checkWorkbenchACP runs an ACP scenario against an isolated daemon and peer.
func checkWorkbenchACP(t *testing.T, scenario string) {
	t.Helper()
	// Arrange the real daemon, fresh persistent store and a controllable peer replacing only the external CLI.
	dir := t.TempDir()
	stateSeed.Copy(t, dir)
	flows, worker := managedFixtures(t, dir)
	require.NoError(t, os.Link(filepath.Join(flows, "review.yaml"), filepath.Join(flows, "build.yaml")))
	exe, err := os.Executable()
	require.NoError(t, err)
	bin := filepath.Join(dir, "agy")
	const peerScriptFormat = `#!/bin/sh
if [ "$1" = --version ]; then echo 'agy 1.6.6'; exit; fi
if [ "$1" = models ] || [ "$1" = usage ]; then exit 1; fi
` + raceChildShell + `exec %q -test.run=^TestWorkbenchACPPeer$ -- "$@"
`
	require.NoError(t, os.WriteFile(bin, fmt.Appendf(nil, peerScriptFormat, exe), 0o700))
	gate := filepath.Join(dir, "release")
	require.NoError(t, syscall.Mkfifo(gate, 0o600))
	signal, err := os.OpenFile(gate, os.O_RDWR|syscall.O_NONBLOCK, 0)
	require.NoError(t, err)
	defer func() { _ = signal.Close() }()
	peerReadyPath := filepath.Join(dir, "peer-ready")
	require.NoError(t, syscall.Mkfifo(peerReadyPath, 0o600))
	peerReady, err := os.OpenFile(peerReadyPath, os.O_RDWR|syscall.O_NONBLOCK, 0)
	require.NoError(t, err)
	defer func() { _ = peerReady.Close() }()
	scenario, generic := strings.CutPrefix(scenario, "generic-")
	profile := "antigravity"
	switch {
	case generic:
		profile = "generic, extra_args: [--headless]"
	case scenario == "startup-cancel":
		profile += ", startup_retry_initial_delay_seconds: 30"
	case scenario == "startup-retry-timeout":
		// Leave headroom for two -race subprocess launches before attempt 2 stalls inside session/new.
		profile += ", startup_retry_initial_delay_seconds: 0.01, startup_retry_timeout_seconds: 3"
	case strings.HasPrefix(scenario, "startup-"):
		profile += ", startup_retry_initial_delay_seconds: 0.01"
	}
	waitSetting := ""
	if scenario == "tool" || (generic && scenario == "controls") {
		waitSetting = ", max_wait_seconds: 300"
	}
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `workflows_dir: %q
server: {state_dir: %q, port: 0}
backends:
  fixture: {type: pi, bin: %q}
  root: {type: acp, profile: %s, bin: %q, env: {SCENARIO: %q, SUBFLEET_SESSION_ID: sf-99}}
agents:
  worker: {backend: fixture, description: Worker}
orchestrator:
  agents: [worker]
  workflows: [review, build]
  managed: {coding: {backend: root, model: fixture, thinking: high, instructions: Shared%s}}
`, flows, dir, worker, profile, bin, scenario, waitSetting), 0o600))
	ctx, cancel := context.WithTimeout(t.Context(), managedScenarioTimeout)
	defer cancel()
	client, stop := startACPDaemon(t, ctx, path)
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	// Act before any task input, including a workflow on the first launch.
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	require.NoError(t, err)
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
	wait := func(ready func(*operator.WebTaskResponse) bool) *operator.WebTaskResponse {
		t.Helper()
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
		check := func() *operator.WebTaskResponse {
			current, getErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
			require.NoError(t, getErr)
			require.NotNil(t, current.JSON200)
			if ready(current.JSON200) {
				return current.JSON200
			}
			return nil
		}
		// Check current state once after subscribing so an already-emitted transition cannot be missed.
		if current := check(); current != nil {
			return current
		}
		scanner := bufio.NewScanner(stream.Body)
		for scanner.Scan() {
			if scanner.Text() != "event: task_changed" {
				continue
			}
			if current := check(); current != nil {
				return current
			}
		}
		t.Fatalf("no ACP progress: %v", scanner.Err())
		return nil
	}
	settled := func(v *operator.WebTaskResponse) bool {
		// Stop can release the handle before its exclusion is cleared.
		return !lo.FromPtr(v.Chat.Stopping) && v.Chat.Status != "working" && v.Chat.Status != "starting" &&
			v.Chat.Controls.ActiveOperation == nil
	}
	if scenario == "startup-cancel" {
		// Act once the failed attempt is reaped and the daemon publishes the scheduled retry backoff.
		retrying := wait(func(v *operator.WebTaskResponse) bool {
			return v.Chat != nil && v.Chat.Status == "starting" && v.Chat.StartupStatus != nil
		})
		require.Contains(t, *retrying.Chat.StartupStatus, "Retrying startup")
		reserved, e := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
			OperationId:        "before-startup-stop",
			Text:               "message",
			Binding:            nil,
			Command:            nil,
			Epoch:              nil,
			CapabilityRevision: nil,
			SteerAttempt:       nil,
		})
		require.NoError(t, e)
		require.NotNil(t, reserved.JSON202, string(reserved.Body))
		scope, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		require.NotNil(t, scope.JSON200)
		stopResult, e := client.StopWorkWithResponse(ctx, operator.WebStop{
			OperationId: "cancel",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  scope.JSON200.ScopeToken,
		})
		require.NoError(t, e)
		require.NotNil(t, stopResult.JSON202, string(stopResult.Body))
	}
	if scenario == "ignored" || scenario == "startup-late" {
		// Assert capabilities alone remain unpublished before bound tool listing completes,
		// even after an abandoned bridge tried to list.
		require.NoError(t, peerReady.SetReadDeadline(time.Now().Add(20*time.Second)))
		_, err = peerReady.Read(make([]byte, 1))
		require.NoError(t, err)
		current, getErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, getErr)
		require.NotNil(t, current.JSON200)
		pending := current.JSON200
		require.Equal(t, "starting", pending.Chat.Status)
		require.Empty(t, pending.Chat.Controls.Commands)
		require.Empty(t, pending.Chat.Controls.Models)
		require.True(t, pending.Chat.CanSend)
		require.False(t, pending.Chat.Controls.CanQueue)
		// Act by releasing the peer to discover through its replacement bridge or disconnect.
		_, err = signal.WriteString("x")
		require.NoError(t, err)
	}
	if scenario == "ignored" {
		failed := wait(settled)
		require.Equal(t, "failed", failed.Chat.Status)
		return
	}
	v := wait(settled)
	if strings.HasPrefix(scenario, "startup-") {
		// Assert startup retries rotate the bridge proof cleanly without an implicit prompt or abandoned session ID.
		calls, e := os.ReadFile(filepath.Join(dir, "startup-calls"))
		require.NoError(t, e)
		if scenario == "startup-cancel" {
			require.Equal(t, new("canceled"), v.Chat.Delivery)
			require.Equal(t, "session/new\n", string(calls))
			require.Equal(t, "released", v.Chat.Status)
			require.True(t, v.Chat.CanSend)
			require.True(t, v.Chat.Controls.CanSelectWorkflow)
			return
		}
		if scenario == "startup-retry-timeout" {
			require.Equal(t, "failed", v.Chat.Status)
			require.Nil(t, v.Chat.StartupStatus)
			require.NotNil(t, v.Chat.Error)
			require.Contains(t, *v.Chat.Error, "TLS handshake timeout")
			require.Contains(t, *v.Chat.Error, "session/new timed out")
			require.Equal(t, "session/new\nsession/new\n", string(calls))
			return
		}
		require.Nil(t, v.Chat.Delivery)
		require.Equal(t, "session/new\nsession/new\n", string(calls))
	}
	// Assert a permission dialog prevents readiness even with a successful bridge handshake.
	if scenario == "approval" {
		require.False(t, v.Chat.CanSend)
		require.Contains(t, *v.Chat.Error, "session/request_permission")
		return
	}
	if scenario == "echo" {
		// Assert an invalid-params echo retains the cause, never the launched proof.
		require.NotNil(t, v.Chat.Error)
		require.Contains(t, *v.Chat.Error, "bad server")
		// rand.Text produces at least 26 base32 characters, independent of wrapping.
		_, encoded, _ := strings.Cut(*v.Chat.Error, "credential=")
		require.Less(t, len(strings.TrimRight(encoded, "\"")), 26)
		return
	}
	if scenario == "missing-readback" {
		require.False(t, v.Chat.CanSend)
		require.NotNil(t, v.Chat.Error)
		return
	}
	if v.Chat.Error != nil {
		t.Fatal(*v.Chat.Error)
	}
	require.True(t, v.Chat.CanSend)
	require.Len(t, v.Workflows, 1)
	c := v.Chat.Controls
	require.Equal(t, !generic, c.Steer)
	require.Equal(t, !generic, c.Compact)
	require.Equal(t, "high", c.Effective.Thinking)
	require.Len(t, c.Commands, 2)
	require.Equal(t, "/review", c.Commands[0].Name)
	require.Equal(t, "/stop", c.Commands[1].Name)
	msg := operator.WebMessage{
		Binding:            nil,
		OperationId:        "send",
		Text:               "message",
		Epoch:              nil,
		CapabilityRevision: nil,
		Command:            nil,
		SteerAttempt:       nil,
	}
	if scenario == "switch" {
		checkWorkflowSwitch(t, ctx, client, options.JSON200.Revision, v, msg, func() *operator.WebTaskResponse {
			return wait(settled)
		})
		return
	}
	if scenario == "steer" {
		require.NotNil(t, c.Images)
		require.NotNil(t, c.SteerImages)
		sent, err := upload.SendMessage(ctx, t, client, id, msg)
		require.NoError(t, err)
		require.NotNil(t, sent.JSON202, string(sent.Body))
		checkACPSteer(t, ctx, client, id, wait, settled)
		return
	}
	if scenario == "image-refusal" {
		checkGenericACPImageRefusal(
			t,
			ctx,
			client,
			id,
			c,
			msg,
			func() *operator.WebTaskResponse { return wait(settled) },
		)
		return
	}
	var images [][]byte
	if scenario == "controls" || scenario == "clamp" || scenario == "command-failure" || scenario == "fixed" {
		next, done := checkACPCommand(t, ctx, client, id, scenario, generic, v, msg, wait, settled)
		if done {
			return
		}
		v = next
		c = v.Chat.Controls
		require.NotNil(t, c.Images)
		if scenario == "fixed" {
			require.Empty(t, c.Models)
			require.NotNil(t, c.SteerImages)
		} else {
			require.Len(t, c.Models, 2)
			require.Equal(t, []string{"low", "high"}, c.Models[0].Thinking)
			require.Empty(t, c.Models[1].Thinking)
			// Act with an unconfirmed pair, including a level shared by the generic peer's models.
			choice := operator.WebSettings{
				OperationId:        "select",
				Epoch:              v.Chat.Epoch,
				CapabilityRevision: c.CapabilityRevision,
				Revision:           c.SettingsRevision,
				Model:              "next",
				Thinking:           "low",
			}
			change, changeErr := client.ChangeSettingsWithResponse(ctx, id, choice)
			require.NoError(t, changeErr)
			// Assert only the model can be selected before the peer publishes its dependent levels.
			require.NotNil(t, change.JSON409)
			choice.Thinking = ""
			change, changeErr = client.ChangeSettingsWithResponse(ctx, id, choice)
			require.NoError(t, changeErr)
			require.NotNil(t, change.JSON202, string(change.Body))
		}
		images = append(images, screenshot(t, "png"))
	} else {
		require.Nil(t, c.Images)
	}
	if scenario == "controls" {
		wait(func(v *operator.WebTaskResponse) bool {
			return v.Chat.Controls.Effective.Model == "next" &&
				v.Chat.Controls.Effective.Thinking == "off" &&
				len(v.Chat.Controls.Models) == 2 &&
				len(v.Chat.Controls.Models[1].Thinking) > 0
		})
	}
	// Act with a first ordinary turn. The peer holds settlement until the queue is durable.
	sent, err := upload.SendMessage(ctx, t, client, id, msg, images...)
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	if scenario == "tool" || scenario == "discovery" || scenario == "disconnect" {
		queued, e := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "queue",
			Text:        "later",
		})
		require.NoError(t, e)
		require.NotNil(t, queued.JSON202, string(queued.Body))
		if scenario != "discovery" {
			// Assert the child reservation alone commits execution before the parent emits output.
			wait(func(v *operator.WebTaskResponse) bool {
				return len(v.Sessions) == 1 && v.Chat.Delivery != nil && *v.Chat.Delivery == "acknowledged"
			})
		}
		_, e = signal.WriteString("x")
		require.NoError(t, e)
	}
	if scenario == "controls" {
		// Assert incremental output is visible before a kind change or terminal response.
		wait(func(v *operator.WebTaskResponse) bool {
			var partial string
			var chunks int
			for _, item := range v.Timeline {
				if item.Kind == "text" {
					partial += *item.Chat.Text
					chunks++
				}
			}
			if partial != "part" {
				return false
			}
			require.Less(t, chunks, len(partial), "the burst should not require one commit per character")
			return true
		})
		_, err = signal.WriteString("x")
		require.NoError(t, err)
	}
	v = wait(settled)
	// Assert pre-write selection holds return cleanly to the paused queue while explicit refusals
	// and uncertain execution remain distinct from acceptance on Delivery.
	switch scenario {
	case "clamp":
		require.Nil(t, v.Chat.Delivery)
		require.Nil(t, v.Chat.Error)
		require.True(t, v.Chat.CanSend)
		require.True(t, v.Chat.Controls.Pending)
		require.True(t, v.Chat.Controls.Paused)
		require.NotNil(t, v.Chat.Controls.Hold)
		require.Equal(t, operator.Selection, v.Chat.Controls.Hold.Kind)
		require.Equal(t, "fixture", v.Chat.Controls.Effective.Model)
		require.Len(t, v.Chat.Controls.Queue, 1)
		require.Equal(t, "message", v.Chat.Controls.Queue[0].Text)
		return
	case "refusal":
		require.NotNil(t, v.Chat.Delivery)
		require.Equal(t, "refused", *v.Chat.Delivery)
		require.True(t, v.Chat.CanSend)
		return
	case "limit":
		require.NotNil(t, v.Chat.Delivery)
		require.Equal(t, "acknowledged", *v.Chat.Delivery)
		requireACPOutcome(t, v, "failed")
		return
	case "discovery":
		require.NotNil(t, v.Chat.Delivery)
		require.Equal(t, "uncertain", *v.Chat.Delivery)
		require.Empty(t, v.Sessions)
		require.True(t, v.Chat.Controls.Paused)
		return
	case "tool", "disconnect":
		require.NotNil(t, v.Chat.Delivery)
		require.True(t, v.Chat.Controls.Paused)
		require.Len(t, v.Chat.Controls.Queue, 1)
		require.Len(t, v.Sessions, 1)
		requireACPOutcome(t, v, "failed")
	default:
		require.NotNil(t, v.Chat.Delivery)
		requireACPOutcome(t, v, "completed")
	}
	require.Equal(t, "acknowledged", *v.Chat.Delivery)
	var inputs []string
	for _, item := range v.Timeline {
		if item.Kind == "ordinary_posted" {
			inputs = append(inputs, item.Outgoing.Text)
		}
	}
	if !generic && (scenario == "controls" || scenario == "clamp" || scenario == "fixed") {
		require.Equal(t, []string{"/review", "message"}, inputs)
	} else {
		require.Equal(t, []string{"message"}, inputs)
	}
	if scenario == "fixed" {
		return
	}
	if scenario == "late-tool" {
		// Act after A settled with an outstanding tool. Its result arrives while B awaits a reply.
		msg.OperationId, msg.Text = "second", "second"
		second, e := upload.SendMessage(ctx, t, client, id, msg)
		require.NoError(t, e)
		require.NotNil(t, second.JSON202, string(second.Body))
		v = wait(settled)
		// Assert B was refused, with no second accepted message or tool result attributed to B.
		require.NotNil(t, v.Chat.Delivery)
		require.Equal(t, "refused", *v.Chat.Delivery)
		require.True(t, v.Chat.CanSend)
		var instructions []operator.WebTaskActivity
		for _, item := range v.Timeline {
			switch item.Kind {
			case "ordinary_posted":
				instructions = append(instructions, item)
			case "tool_call", "tool_result":
				require.Equal(t, int64(1), item.Chat.AttemptId)
			}
		}
		// Assert A and B have one placement each, with the refusal owned only by B.
		require.Len(t, instructions, 2)
		first, refused := instructions[0].Outgoing, instructions[1].Outgoing
		require.EqualValues(t, 1, first.AttemptId)
		require.NotEmpty(t, first.ItemId)
		require.Nil(t, first.PendingDelivery)
		require.Nil(t, first.Exception)
		require.EqualValues(t, 2, refused.AttemptId)
		require.Equal(t, operator.WebOutgoingExceptionStatusNotDelivered, refused.Exception.Status)
		return
	}
	if scenario == "controls" {
		require.Equal(t, "next", v.Chat.Controls.Effective.Model)
		require.Equal(t, "off", v.Chat.Controls.Effective.Thinking)
		require.Equal(t, []string{"low", "high"}, v.Chat.Controls.Models[0].Thinking)
		levels := []string{"off"}
		if generic {
			levels = append(levels, "low")
		}
		require.Equal(t, levels, v.Chat.Controls.Models[1].Thinking)
		require.Empty(t, v.Chat.Controls.Desired.Thinking)
		require.False(t, v.Chat.Controls.Pending)
		// Act with the same pair after the dependent choices have been refreshed.
		c = v.Chat.Controls
		change, e := client.ChangeSettingsWithResponse(ctx, id, operator.WebSettings{
			OperationId:        "thinking",
			Epoch:              v.Chat.Epoch,
			CapabilityRevision: c.CapabilityRevision,
			Revision:           c.SettingsRevision,
			Model:              "next",
			Thinking:           "low",
		})
		require.NoError(t, e)
		// Assert only the peer that confirmed the shared level accepts it.
		if generic {
			require.NotNil(t, change.JSON202)
		} else {
			require.NotNil(t, change.JSON409)
		}
		checkACPHistory(t, v.Timeline)
		if !generic {
			return
		}
	}
	// Act on a cold launch with a new loopback address, retaining the native conversation and workflow.
	stop()
	stop = nil
	client, stop = startACPDaemon(t, ctx, path)
	opened, err := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
	require.NoError(t, err)
	require.NotNil(t, opened.JSON202, string(opened.Body))
	after := wait(settled)
	// Assert replay is suppressed and a foreign session never becomes ready.
	if scenario == "unsupported" {
		require.Equal(t, "failed", after.Chat.Status)
		require.NotNil(t, after.Chat.Error)
		return
	}
	if scenario == "wrong-id" {
		require.Equal(t, "failed", after.Chat.Status)
		require.Contains(t, *after.Chat.Error, "foreign")
		return
	}
	require.True(t, after.Chat.CanSend)
	require.Equal(t, v.Workflows, after.Workflows)
	require.Equal(t, v.Chat.Controls.Paused, after.Chat.Controls.Paused)
	if scenario == "controls" {
		// Assert the fresh handle exposes only its configured model's levels, not the saved pair.
		c = after.Chat.Controls
		require.True(t, c.Pending)
		require.Equal(t, "fixture", c.Effective.Model)
		require.Equal(t, "high", c.Effective.Thinking)
		require.Empty(t, c.Models[1].Thinking)
		require.Equal(t, "next", c.Desired.Model)
		require.Equal(t, "low", c.Desired.Thinking)
	}
	if scenario == "load" || scenario == "controls" {
		// Act on the continued conversation with fresh guidance and any saved settings.
		msg.Text, msg.OperationId = "second", "follow-up"
		follow, e := upload.SendMessage(ctx, t, client, id, msg)
		require.NoError(t, e)
		require.NotNil(t, follow.JSON202, string(follow.Body))
	}
	if scenario == "controls" {
		// Assert readback precedes native dispatch but does not retire the pending override.
		dispatch := wait(func(v *operator.WebTaskResponse) bool {
			return settled(v) || v.Chat.Delivery != nil && *v.Chat.Delivery == "dispatching"
		})
		require.NotNil(t, dispatch.Chat.Delivery)
		require.Equal(t, "dispatching", *dispatch.Chat.Delivery)
		require.Equal(t, c.Desired, dispatch.Chat.Controls.Effective)
		require.True(t, dispatch.Chat.Controls.Pending)

		// Act by releasing the peer's first evidence of acceptance.
		_, err = signal.WriteString("x")
		require.NoError(t, err)
		accepted := wait(func(v *operator.WebTaskResponse) bool {
			return v.Chat.Delivery != nil && *v.Chat.Delivery == "acknowledged"
		})
		// Assert the override is now in use.
		require.False(t, accepted.Chat.Controls.Pending)

		// Act by queuing before the peer resets the model and removes the saved level.
		queued, e := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "queue",
			Text:        "later",
		})
		require.NoError(t, e)
		require.NotNil(t, queued.JSON202, string(queued.Body))
		_, err = signal.WriteString("x")
		require.NoError(t, err)
		after = wait(settled)
		// Assert the refreshed readback is visible and the unsent queued turn returned cleanly to the paused queue.
		require.Nil(t, after.Chat.Delivery)
		require.Nil(t, after.Chat.Error)
		require.True(t, after.Chat.Controls.Pending)
		require.Equal(t, c.Desired, after.Chat.Controls.Desired)
		require.Equal(t, "next", after.Chat.Controls.Effective.Model)
		require.Equal(t, "off", after.Chat.Controls.Effective.Thinking)
		require.Equal(t, []string{"off"}, after.Chat.Controls.Models[1].Thinking)
		require.True(t, after.Chat.Controls.Paused)
		require.NotNil(t, after.Chat.Controls.Hold)
		require.Equal(t, operator.Selection, after.Chat.Controls.Hold.Kind)
		require.Len(t, after.Chat.Controls.Queue, 1)
		require.Equal(t, "later", after.Chat.Controls.Queue[0].Text)
		for _, item := range after.Timeline {
			require.False(
				t,
				item.Kind == "ordinary_posted" && item.Outgoing.AttemptId == *after.Chat.AttemptId,
				"returned unsent attempt should not remain visible in the timeline",
			)
		}
	}
	if scenario == "load" {
		after = wait(settled)
		// Assert the original and new turns share one conversation.
		require.Equal(t, int64(2), *after.Chat.AttemptId)
		requireACPOutcome(t, after, "completed")
	}
	for _, item := range after.Timeline {
		if item.Chat != nil && item.Chat.Text != nil {
			require.NotEqual(t, "replayed", *item.Chat.Text)
		}
	}
}
