//go:build !integration

package submission

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestPiGroup checks flat image references and encoded rejection before the barrier.
func TestPiGroup(t *testing.T) {
	t.Parallel()
	// Arrange an image-only second item and a model with a tiny request budget.
	var input uc.Input
	input.Text = "first"
	input.Trailing = []uc.Prompt{{Text: "", Images: []chat.ImageInput{{}}}}
	var model nativeModel
	model.Limits.RequestBytes = 1
	// Act before hitting a transport.
	body, images := piGroup(input)
	call, err := newRPCCall(framing.CommandPrompt, body, "", "")
	require.NoError(t, err)
	err = call.attach(nil, chat.Capabilities{}, model)
	// Assert the image range follows the first message and even text alone exceeds the limit.
	require.Len(t, images, 1)
	require.Contains(t, body, "first")
	require.Contains(t, body, "1-1")
	require.ErrorAs(t, err, new(uc.OverflowError))
}

// TestPiGroupCommands checks the managed preflight before any input barrier or prompt write.
func TestPiGroupCommands(t *testing.T) {
	t.Parallel()
	// Arrange a mixed registry, including a hidden extension and a template.
	var registry nativeRegistry
	require.NoError(
		t,
		json.Unmarshal(
			[]byte(
				`{"commands":[{"name":"fixture","source":"extension"},
 {"name":"skill:review","source":"skill","description":"Review code"},
 {"name":"template","source":"prompt"},{"name":"mcp","source":"extension"}]}`,
			),
			&registry,
		),
	)
	// Act on original messages, including each member of a group.
	caps := registry.capabilities(nativeState{}, 1)
	// Assert only explicit extensions can run standalone.
	require.Len(t, caps.Commands, 2)
	require.Equal(t, "Review code", caps.Commands[1].Description)
	require.True(t, caps.Advertises("/fixture args", "/fixture"))
	require.False(t, caps.Advertises("/skill:review args", "/skill:review"))
	for _, text := range []string{
		"/fixture args", "/template body", "/mcp", "/skill:removed task", "/skill:review\ntask",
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
		require.Error(t, registry.checkManagedCommands(input))
	}
}

// TestSkillExpansion checks that a different skill, raw invocation or changed arguments cannot prove delivery.
func TestSkillExpansion(t *testing.T) {
	t.Parallel()
	// Arrange the queued Pi expansion.
	const expanded = "<skill name=\"review\" location=\"/file\">\nbody\n</skill>\n\ntask"
	// Act and assert the name, path and argument must all match.
	require.True(t, matchesExpansion("/skill:review task", "/file", expanded))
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
	transport := NewTransport(nil, nil, 1, events)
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

// TestManagedPiStartupDiagnostics keeps redacted notices alongside each qualification failure.
func TestManagedPiStartupDiagnostics(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"deadline", "closed", "listing", "inventory"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange startup notices before the worker starts waiting on the reader.
			ctx := t.Context()
			done := make(chan struct{})
			transport := NewTransport(nil, done, 1, nil)
			ext := launch.Extension{
				ID:    "",
				Nonce: "launch",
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
				Guidance: "",
			}
			switch scenario {
			case "deadline":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Time{})
				defer cancel()
			case "closed":
				close(done)
			default:
				notify(`"notifyType":"info","message":"{\"nonce\":\"launch\",\"tools\":[]}"`)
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
	transport := NewTransport(nil, make(chan struct{}), 1, nil)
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
	require.EqualError(t, transport.managed.startup.readerFailure(context.Canceled), context.Canceled.Error())
}
