//go:build !integration

package submission

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestIdleQualification checks idle prerequisites and fresh history.
func TestIdleQualification(t *testing.T) {
	t.Parallel()
	// Arrange an idle persistent session with no loaded messages.
	var state nativeState
	state.ID, state.File = "session", "/session"
	// Act and assert fresh sessions must start without history.
	require.NoError(t, state.checkIdle("session"))
	require.NoError(t, state.validateFresh(launch.Snapshot{}, false))
	state.Messages = 1
	require.Error(t, state.validateFresh(launch.Snapshot{}, false))
	// Assert each independent idle prerequisite.
	require.Error(t, state.checkIdle("other"))
	state.Streaming = true
	require.Error(t, state.checkIdle("session"))
	state.Streaming, state.Pending = false, 1
	require.Error(t, state.checkIdle("session"))
	state.Pending, state.Compacting = 0, true
	require.Error(t, state.checkIdle("session"))
	state.Compacting, state.File = false, ""
	require.Error(t, state.checkIdle("session"))
}

// TestPiGroup checks one flattened native message against each published count ceiling.
func TestPiGroup(t *testing.T) {
	t.Parallel()
	// Arrange a five-image group and a model whose downstream byte limit is not an RPC limit.
	metadata := chat.Image{
		ID:        "image",
		MediaType: "image/webp",
		Size:      1,
		Width:     3000,
		Height:    100,
	}
	part := chat.ImageInput{
		Image: metadata,
		Data:  []byte{1},
	}
	var input uc.Input
	input.Text = "first"
	input.Images = []chat.ImageInput{part, part}
	input.Trailing = []uc.Prompt{{Text: "second", Images: []chat.ImageInput{part, part, part}}}
	var state nativeState
	require.NoError(t, json.Unmarshal([]byte(`{"model":{"id":"fixture","provider":"local","input":["image"],
		"inputLimits":{"maxRequestBytes":1,"images":{"maxPerMessage":6,"maxPerRequest":5}}}}`), &state))
	caps := (nativeRegistry{}).capabilities(state, 1, "")
	body, images := piGroup(input)
	call, err := newRPCCall(framing.CommandPrompt, body, "", "")
	require.NoError(t, err)

	// Act by attaching exactly five images, within both published ceilings.
	err = call.attach(images, caps, state.Model)
	// Assert Pi gets all images in one command and references their grouped ranges.
	require.NoError(t, err)
	require.Len(t, call.command.Images, 5)
	require.Contains(t, body, "first\n[Attached images 1-2]")
	require.Contains(t, body, "second\n[Attached images 3-5]")

	// Act by increasing the group beyond its per-request limit.
	err = call.attach(append(images, part), caps, state.Model)
	// Assert that the request ceiling applies to the flattened group.
	require.ErrorContains(t, err, "at most 5 images per request")

	// Act with a newly narrowed live model whose per-message ceiling is lower than the catalog's.
	state.Model.Limits.Images.Message = 4
	err = call.attach(images, caps, state.Model)
	// Assert the same flat message is also subject to the live per-message ceiling.
	require.ErrorContains(t, err, "at most 4 images per message")
}

// TestPiImageCapabilities checks the exact independent state and catalog count limits.
func TestPiImageCapabilities(t *testing.T) {
	t.Parallel()
	// Arrange a partial catalog entry, an unlimited model, and a text-only model.
	var state nativeState
	require.NoError(t, json.Unmarshal([]byte(`{"model":{"id":"active","provider":"local","input":["image"],
		"inputLimits":{"images":{"maxPerMessage":12}}}}`), &state))
	var registry nativeRegistry
	require.NoError(t, json.Unmarshal([]byte(`{"models":[
		{"id":"active","provider":"local","inputLimits":{"images":{"maxPerMessage":20,"maxPerRequest":18}}},
		{"id":"unlimited","provider":"local","input":["image"]},
		{"id":"text","provider":"local","input":["text"]}]}`), &registry))

	// Act by publishing discovered capabilities.
	caps := registry.capabilities(state, 1, "")
	// Assert the active model intersects reported limits without fabricating others.
	require.Equal(t, chat.ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.Some(int32(12)),
		MaxPerRequest: mo.Some(int32(18)),
	},
		caps.Images[state.Model.name()])
	require.Equal(t, chat.ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.None[int32](),
	},
		caps.Images["local/unlimited"])
	require.False(t, caps.Images["local/text"].Supported)
}

// TestPiGroupCommands checks the managed preflight before any input barrier or prompt write.
func TestPiGroupCommands(t *testing.T) {
	t.Parallel()
	// Arrange a mixed registry, including the reserved wake extension and a template.
	var registry nativeRegistry
	require.NoError(
		t,
		json.Unmarshal(
			[]byte(
				`{"commands":[{"name":"fixture","source":"extension"},
 {"name":"skill:review","source":"skill","description":"Review code"},
 {"name":"template","source":"prompt"},{"name":"mcp","source":"extension"},
 {"name":"wake-private","source":"extension"}]}`,
			),
			&registry,
		),
	)
	// Act on original messages, including each member of a group.
	require.NoError(t, registry.verifyWake("wake-private"))
	caps := registry.capabilities(nativeState{}, 1, "wake-private")
	// Assert only explicit extensions can run standalone.
	require.Len(t, caps.Commands, 2)
	require.Equal(t, "Review code", caps.Commands[1].Description)
	require.True(t, caps.Advertises("/fixture args", "/fixture"))
	require.False(t, caps.Advertises("/skill:review args", "/skill:review"))
	require.False(t, caps.Advertises("/wake-private", "/wake-private"))
	for _, text := range []string{
		"/fixture args", "/template body", "/mcp", "/skill:removed task", "/skill:review\ntask", "/wake-private",
	} {
		_, err := registry.checkPrompt(text, false)
		require.Error(t, err)
	}
	for _, text := range []string{"ordinary", "/unknown", "/skill:review task"} {
		_, err := registry.checkPrompt(text, false)
		require.NoError(t, err)
	}
	for _, pair := range [][2]string{
		{"ordinary", "/fixture args"}, {"/fixture args", "ordinary"}, {"ordinary", "/skill:review task"},
	} {
		var input uc.Input
		input.Text = pair[0]
		input.Trailing = []uc.Prompt{{Text: pair[1], Images: nil}}
		_, err := registry.checkManagedCommands(input)
		require.Error(t, err)
	}
}

// TestSkillExpansion checks that a different skill, raw invocation or changed arguments cannot prove delivery.
func TestSkillExpansion(t *testing.T) {
	t.Parallel()
	// Arrange the queued Pi expansions, including embedded closing tags in body and arguments.
	const (
		expanded         = "<skill name=\"review\" location=\"/file\">\nbody\n</skill>\n\ntask"
		embeddedBody     = "<skill name=\"review\" location=\"/file\">\nexample\n</skill>\ntrailing\n</skill>\n\ntask"
		closingTagInArgs = "<skill name=\"review\" location=\"/file\">\nbody\n</skill>\n\nfix </skill> tag"
	)
	// Act and assert the name, path and argument must all match.
	require.True(t, matchesExpansion("/skill:review task", "/file", expanded))
	require.True(t, matchesExpansion("/skill:review task", "/file", embeddedBody))
	require.True(t, matchesExpansion("/skill:review fix </skill> tag", "/file", closingTagInArgs))
	require.False(t, matchesExpansion("/skill:other task", "/file", expanded))
	require.False(t, matchesExpansion("/skill:review other", "/file", expanded))
	require.False(t, matchesExpansion("/skill:review task", "/other", expanded))
	require.False(t, matchesExpansion("/skill:review task", "/file", "/skill:review task"))
}

// TestManagedSteeringRevision verifies that steering and catalog changes invalidate earlier bindings.
func TestManagedSteeringRevision(t *testing.T) {
	t.Parallel()
	// Arrange a managed session with unchanged model and command metadata.
	events := make(chan uc.DriverEvent)
	transport := NewTransport(nil, nil, 1, false, events)
	transport.Attach(launch.Extension{}, "", true)
	for revision := int64(1); revision <= 5; revision++ {
		caps := transport.managed.caps
		caps.Revision = revision
		caps.Steer = true
		caps.SteerImages = revision >= 2
		// Act by changing one steering flag or one catalog property at a time.
		if revision >= 3 {
			entry := chat.Command{
				Name:        "/review",
				Source:      "fixture",
				Kind:        chat.Standalone,
				Description: "Review",
			}
			if revision >= 4 {
				entry.Description = "Review code"
			}
			if revision == 5 {
				entry.Kind = chat.PromptBound
			}
			caps.Commands = []chat.Command{entry}
		}
		result := make(chan error, 1)
		go func() { result <- transport.replace(t.Context(), caps) }()
		// Assert the new snapshot crosses the publication barrier.
		select {
		case event := <-events:
			event.Ack <- nil
			require.NoError(t, <-result)
			require.Equal(t, caps, event.Capabilities)
		case err := <-result:
			t.Fatalf("no capability publication: %v", err)
		}
	}
}

// TestManagedProgressNotification checks that working zero counts are active-attempt telemetry only.
func TestManagedProgressNotification(t *testing.T) {
	t.Parallel()
	// Arrange a managed stream with no prompt admitted.
	events := make(chan uc.DriverEvent, 2)
	transport := NewTransport(nil, make(chan struct{}), 41, false, events)
	transport.Attach(launch.Extension{
		ID:          "",
		Nonce:       "nonce",
		WakeCommand: "private",
	}, "", false)
	stream := NewStream(SettlementCallbacks{})
	send := func(message string) {
		t.Helper()
		const notification = `{"type":"extension_ui_request","method":"notify","notifyType":"info","message":%q}`
		line := []byte(fmt.Sprintf(notification, message))
		record, ok := framing.DecodeEnvelope(line)
		require.True(t, ok)
		require.NoError(t, stream.Consume(t.Context(), transport, line, record, nil))
	}
	const zero = `{"type":"progress","nonce":"nonce","waiting":false,"subagents":0,"commands":0}`

	// Act and assert neither progress nor invalid progress qualifies an idle process.
	send(zero)
	require.Empty(t, events)
	require.Empty(t, transport.managed.ready)

	// Act once a turn owns the stream.
	stream.active = true
	stream.turn.attempt = 9
	send(`{"type":"progress","nonce":"foreign","waiting":true,"subagents":1,"commands":0}`)
	send(`{"type":"progress","nonce":"nonce","waiting":true,"subagents":-1,"commands":0}`)
	send(`{"type":"progress","nonce":"nonce","waiting":true,"subagents":1}`)
	send(zero)

	// Assert the snapshot is scoped, authoritative and not an acknowledgment or output.
	require.Len(t, events, 1)
	require.Equal(t, uc.NewBackgroundProgressEvent(41, 9, chat.BackgroundProgress{}), <-events)
	require.Empty(t, transport.managed.ready)
}

// TestPrivateWakeUserInput rejects the reserved invocation before any RPC side effects.
func TestPrivateWakeUserInput(t *testing.T) {
	t.Parallel()
	// Arrange a managed handle without a running process and each supported user input shape.
	transport := NewTransport(nil, nil, 1, false, nil)
	transport.Attach(launch.Extension{
		ID:          "",
		Nonce:       "nonce",
		WakeCommand: "private",
	}, "", true)
	var input uc.Input
	input.Text = "ordinary input"
	input.Trailing = []uc.Prompt{{Text: "/private", Images: nil}}
	var action chat.Action
	action.Text = "/private args"

	// Act through the managed submit, steer and command entry points.
	submit := transport.SubmitManaged(t.Context(), input)
	steer := transport.Steer(t.Context(), action, nil)
	command := transport.Command(t.Context(), action)

	// Assert each path refuses the same reserved command without waiting on the native transport.
	require.ErrorIs(t, submit, errPrivateWakeCommand)
	require.ErrorIs(t, steer, errPrivateWakeCommand)
	require.ErrorIs(t, command, errPrivateWakeCommand)
}

// TestManagedWakeInventory requires exactly one extension invocation, including after registry changes.
func TestManagedWakeInventory(t *testing.T) {
	t.Parallel()
	for _, commands := range []string{
		`[]`,
		`[{"name":"wake-private-2","source":"extension"}]`,
		`[{"name":"wake-private","source":"skill"}]`,
		`[{"name":"wake-private","source":"extension"},{"name":"wake-private","source":"extension"}]`,
		`[{"name":"wake-private","source":"extension"},{"name":"wake-private","source":"prompt"}]`,
	} {
		// Arrange a refreshed registry with no unique extension invocation.
		var registry nativeRegistry
		require.NoError(t, json.Unmarshal([]byte(`{"commands":`+commands+`}`), &registry))

		// Act and assert none can qualify or replace the verified wake command.
		require.Error(t, registry.verifyWake("wake-private"))
	}
}

// TestManagedReadinessPartitionsTools checks private wait, deferred memory, and visible tool admission.
func TestManagedReadinessPartitionsTools(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		listed    []string
		visible   []string
		deferred  []string
		wait      bool
		resumed   bool
		wantError bool
	}{
		{"empty grants", nil, nil, nil, false, false, false},
		{"workflow only", []string{"workflow_find"}, []string{"mcp__subfleet__workflow_find"}, nil, false, false, false},
		{
			"start",
			[]string{"subagent_start", "subagent_wait"},
			[]string{"mcp__subfleet__subagent_start"},
			nil,
			true,
			false,
			false,
		},
		{
			"continuation",
			[]string{"subagent_send", "subagent_wait"},
			[]string{"mcp__subfleet__subagent_send"},
			nil,
			true,
			false,
			false,
		},
		{
			"start missing wait",
			[]string{"subagent_start"},
			[]string{"mcp__subfleet__subagent_start"},
			nil,
			false,
			false,
			true,
		},
		{
			"continuation missing wait",
			[]string{"subagent_send"},
			[]string{"mcp__subfleet__subagent_send"},
			nil,
			false,
			false,
			true,
		},
		{"wait exposed", []string{"subagent_wait"}, []string{"mcp__subfleet__subagent_wait"}, nil, true, false, true},
		{"wait deferred", []string{"subagent_wait"}, nil, []string{"mcp__subfleet__subagent_wait"}, true, false, true},
		{"wait not granted", nil, nil, nil, true, false, true},
		{
			"fresh deferred memory",
			[]string{"init", "memory_recall", "memory_get"},
			[]string{"mcp__subfleet__init"},
			[]string{"mcp__subfleet__memory_recall", "mcp__subfleet__memory_get"},
			false,
			false,
			false,
		},
		{
			"fresh eager memory rejected",
			[]string{"init", "memory_recall"},
			[]string{"mcp__subfleet__init", "mcp__subfleet__memory_recall"},
			nil,
			false,
			false,
			true,
		},
		{
			"non-memory deferred rejected",
			[]string{"workflow_find"},
			nil,
			[]string{"mcp__subfleet__workflow_find"},
			false,
			false,
			true,
		},
		{
			"missing deferred memory rejected",
			[]string{"init", "memory_recall"},
			[]string{"mcp__subfleet__init"},
			nil,
			false,
			false,
			true,
		},
		{
			"duplicate memory in visible and deferred rejected",
			[]string{"init", "memory_recall"},
			[]string{"mcp__subfleet__init", "mcp__subfleet__memory_recall"},
			[]string{"mcp__subfleet__memory_recall"},
			false,
			true,
			true,
		},
		{
			"unexpected unlisted deferred tool rejected",
			[]string{"init"},
			[]string{"mcp__subfleet__init"},
			[]string{"mcp__subfleet__memory_recall"},
			false,
			false,
			true,
		},
		{
			"resumed allows previously loaded memory tool in visible set",
			[]string{"init", "memory_recall", "memory_get"},
			[]string{"mcp__subfleet__init", "mcp__subfleet__memory_recall"},
			[]string{"mcp__subfleet__memory_get"},
			false,
			true,
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the first bound listing and extension inventory.
			var report readiness
			report.Tools, report.Deferred, report.PrivateWait = tc.visible, tc.deferred, tc.wait

			// Act by checking the inventory partition.
			err := report.checkTools(tc.listed, tc.resumed)

			// Assert qualification reflects the actual grant set.
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestManagedReadinessReports binds asynchronous tool registration and the wake invocation to startup.
func TestManagedReadinessReports(t *testing.T) {
	t.Parallel()
	for _, reportedWake := range []string{"private", "foreign", ""} {
		// Arrange an initial empty snapshot followed by continuation-only access.
		transport := NewTransport(nil, make(chan struct{}), 41, false, nil)
		transport.Attach(launch.Extension{
			ID:          "",
			Nonce:       "nonce",
			WakeCommand: "private",
		}, "", false)
		require.NoError(t, transport.managed.observeNotice(t.Context(), "info", `{"nonce":"nonce","tools":["other"]}`))
		var empty, ready readiness
		empty.Type, empty.Nonce, empty.WakeCommand = noticeReadiness, "nonce", "private"
		ready.Type, ready.Nonce, ready.WakeCommand = noticeReadiness, "nonce", reportedWake
		ready.Tools, ready.PrivateWait = []string{"mcp__subfleet__subagent_send"}, true
		transport.managed.ready <- empty
		transport.managed.ready <- ready
		var open uc.ManagedOpen
		open.ListedTools = func(context.Context) ([]string, error) {
			return []string{"subagent_send", "subagent_wait"}, nil
		}

		// Act without accepting the first, not-yet-complete snapshot.
		qualified, err := transport.awaitReadiness(t.Context(), open)

		// Assert qualification requires the exact wake command alongside the authorized partition.
		if reportedWake == "private" {
			require.NoError(t, err)
			require.Equal(t, ready, qualified)
		} else {
			require.Error(t, err)
		}
	}
}

// TestManagedPiStartupDiagnostics keeps redacted notices alongside each qualification failure.
func TestManagedPiStartupDiagnostics(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"deadline", "closed", "listing", "inventory"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange startup notices before the worker starts waiting on the reader.
			ctx := t.Context()
			done := make(chan struct{})
			transport := NewTransport(nil, done, 1, false, nil)
			ext := launch.Extension{
				ID:          "",
				Nonce:       "launch",
				WakeCommand: "wake-private",
			}
			transport.Attach(ext, "test-proof", false)
			stream := NewStream(SettlementCallbacks{})
			notify := func(body string) {
				t.Helper()
				line := []byte(`{"type":"extension_ui_request","method":"notify",` + body + "}")
				record, ok := framing.DecodeEnvelope(line)
				require.True(t, ok)
				require.NoError(t, stream.Consume(ctx, transport, line, record, nil))
			}
			notify(`"notifyType":"info","message":"not a diagnostic"`)
			require.NoError(t, transport.managed.observeNotice(ctx, "info", `{"nonce":"unrelated","tools":["other"]}`))
			notify(
				`"notifyType":"warning","message":"offline: ` +
					`test-proof /tmp/mcp.json gateway HTTP 401 Authorization: Bearer secret1; denied"`,
			)
			notify(
				`"notifyType":"error","message":"authorization: Basic secret2, BEARER secret3, ` +
					`Authorization: secret4, Authorization: Token secret5"`,
			)
			notify(`"notifyType":"warning","message":"gateway HTTP 400: {\"Authorization\": [\"Basic secret6\",` +
				`\"Token secret7\"], \"X-Api-Key\": [\"secret8\"], \"Api-Key\": \"secret9\"}; bad request"`)
			notify(`"notifyType":"warning","message":"HTTP 403: {\"Api-Key\": [\"secret10..."`)
			notify(`"notifyType":"warning","message":"/project/mcp.json: invalid JSON"`)
			notify(`"notifyType":"error","message":"load failed: test-proof/test-proof"`)
			open := uc.ManagedOpen{
				Request:    uc.LaunchRequest{},
				DaemonURL:  "",
				Proof:      "test-proof",
				RetryProof: nil,
				ListedTools: func(ctx context.Context) ([]string, error) {
					if scenario == "listing" {
						return nil, context.DeadlineExceeded
					}
					return []string{"init"}, ctx.Err()
				},
				Guidance:       "",
				LaunchOverride: mo.None[chat.Selection](),
			}
			switch scenario {
			case "deadline":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Time{})
				defer cancel()
			case "closed":
				close(done)
			default:
				notify(
					`"notifyType":"info","message":"{\"type\":\"readiness\",\"nonce\":\"launch\",` +
						`\"tools\":[\"mcp__subfleet__different\"]}"`,
				)
			}

			// Act without a live process: all failures precede the first state query.
			err := transport.Qualify(ctx, launch.Snapshot{}, open)

			// Assert the original cause survives; notices neither qualify nor leak the binding.
			require.Error(t, err)
			if scenario == "deadline" || scenario == "listing" {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
			if scenario == "inventory" {
				require.ErrorContains(t, err, "init")
			}
			require.ErrorContains(t, err, "warning")
			require.ErrorContains(t, err, "offline")
			require.ErrorContains(t, err, "/tmp/mcp.json gateway HTTP 401")
			require.ErrorContains(t, err, "denied")
			require.ErrorContains(t, err, "gateway HTTP 400")
			require.ErrorContains(t, err, "bad request")
			require.ErrorContains(t, err, "/project/mcp.json: invalid JSON")
			require.NotContains(t, err.Error(), "secret")
			require.ErrorContains(t, err, "error")
			require.ErrorContains(t, err, "load failed")
			require.NotContains(t, err.Error(), "test-proof")
			require.NotContains(t, err.Error(), "not a diagnostic")
		})
	}
}

// TestManagedPiLateWarning checks that a slow server's warning only reaches the owner log.
//
//nolint:paralleltest // Capture the process-wide logger.
func TestManagedPiLateWarning(t *testing.T) {
	// Arrange a qualified transport and capture the process-wide logger serially.
	var logs bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	transport := NewTransport(nil, make(chan struct{}), 1, false, nil)
	transport.Attach(launch.Extension{}, "test-proof", false)
	require.NoError(t, transport.managed.startup.finish(nil))
	stream := NewStream(SettlementCallbacks{})
	line := []byte(`{"type":"extension_ui_request","method":"notify","notifyType":"warning",` +
		`"message":"slow-peer HTTP 403: Authorization: Bearer secret; test-proof\n` +
		`ext-peer: MCP HTTP request failed with status 400: ` +
		`{\"X-Auth-Token\":[\"tok-canary\"],\"Cookie\":[\"sid-canary\"]}\n` +
		`other-peer: connection refused"}`)
	record, ok := framing.DecodeEnvelope(line)
	require.True(t, ok)

	// Act after the managed bridge is ready.
	require.NoError(t, stream.Consume(t.Context(), transport, line, record, nil))

	// Assert the operator sees the cause but later failures do not inherit it.
	require.Contains(t, logs.String(), "slow-peer HTTP 403")
	require.Contains(t, logs.String(), "ext-peer: MCP HTTP request failed with status 400")
	require.Contains(t, logs.String(), "other-peer: connection refused")
	require.NotContains(t, logs.String(), "secret")
	require.NotContains(t, logs.String(), "tok-canary")
	require.NotContains(t, logs.String(), "sid-canary")
	require.NotContains(t, logs.String(), "test-proof")
	suppress, lossErr := transport.managed.startup.recordLoss(context.Canceled)
	require.False(t, suppress)
	require.EqualError(t, lossErr, context.Canceled.Error())
	_, redactedLoss := transport.managed.startup.recordLoss(errors.New("late stderr leak test-proof"))
	require.NotContains(t, redactedLoss.Error(), "test-proof")
}
