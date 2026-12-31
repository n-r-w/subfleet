//go:build !integration

package chattitle

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/pkg/texthygiene"
)

// resolvedChatTitleSettings builds a resolved chat.title namespace for tests.
func resolvedChatTitleSettings(
	enabled bool, backend, model, thinking, instructions string, projectKey mo.Option[string],
) settings.ResolvedNamespace {
	global := map[string]settings.Value{
		domainchattitle.FieldEnabled:      settings.BoolValue(enabled),
		domainchattitle.FieldBackend:      settings.StringValue(backend),
		domainchattitle.FieldModel:        settings.StringValue(model),
		domainchattitle.FieldThinking:     settings.StringValue(thinking),
		domainchattitle.FieldInstructions: settings.StringValue(instructions),
	}
	scope := settings.ScopeGlobal
	if projectKey.IsSome() {
		scope = settings.ScopeProject
	}
	return settings.ResolveNamespace(domainchattitle.NamespaceSpec(), scope, projectKey, global, nil)
}

// TestTriggerInitialTitleDisabledPreflightSkipsPromptLoad verifies disabled settings exit before DB prompt load.
func TestTriggerInitialTitleDisabledPreflightSkipsPromptLoad(t *testing.T) {
	t.Parallel()
	// Arrange a service whose global chat.title settings are disabled.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	cfg := NewMockSettingsReader(ctrl)
	runner := NewMockTextRunner(ctrl)
	live := NewMockLiveNotifier(ctrl)
	diag := NewDiagnostics()
	svc := New(repo, cfg, runner, live, diag)

	done := make(chan struct{})
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
		DoAndReturn(func(_ context.Context, _ settings.Namespace, _ mo.Option[string]) (settings.ResolvedNamespace, error) {
			close(done)
			return resolvedChatTitleSettings(
				false,
				"",
				"",
				"",
				domainchattitle.DefaultInstructions,
				mo.None[string](),
			), nil
		})

	// Act by triggering generation, waiting for preflight completion, and closing.
	svc.TriggerInitialTitle("task-disabled", 1)
	<-done
	svc.wg.Wait()
	require.NoError(t, svc.Close())

	// Assert no repository prompt load, runner invocation, or failure diagnostic occurred.
	require.True(t, diag.Get().IsNone())
}

// TestTriggerInitialTitleSuccessClearsDiagnosticsAndNotifiesLive verifies full happy path and redaction.
func TestTriggerInitialTitleSuccessClearsDiagnosticsAndNotifiesLive(t *testing.T) {
	t.Parallel()
	// Arrange enabled settings, a prior failure in Diagnostics, and a prompt with secret + base64 + image.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	cfg := NewMockSettingsReader(ctrl)
	runner := NewMockTextRunner(ctrl)
	live := NewMockLiveNotifier(ctrl)
	diag := NewDiagnostics()
	diag.Record(domainchattitle.Failure{
		Kind:       domainchattitle.FailureCommand,
		Backend:    mo.Some("old"),
		Detail:     "previous failure",
		Timeout:    0,
		OccurredAt: time.Now(),
	})
	svc := New(repo, cfg, runner, live, diag)

	projectKey := mo.Some("p_alpha")
	rawBase64 := strings.Repeat("A", 520)
	const inlineMediaPayload = "shortInlinePNG=="
	const mixedInlineMediaPayload = "aGVsbG8="
	const mixedInlineToken = "sfo_inlineSecret99"
	rawBody := "Fix retry bug sfo_token123\n" +
		`See {"type":"image","data":"` + inlineMediaPayload + `"} in trace` + "\n" +
		`Inspect {"type":"image","data":"` + mixedInlineMediaPayload + `","orchestrator_token":"` +
		mixedInlineToken + `"} here` + "\n" + rawBase64

	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
		Return(resolvedChatTitleSettings(true, "pi-fast", "haiku", "low", "Global guide", mo.None[string]()), nil)
	repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-1", int64(2)).Return(PromptRecord{
		TaskID:      "task-1",
		TitleSource: chat.TitleSourceFallback,
		Body:        rawBody,
		ImageCount:  1,
		ProjectKey:  projectKey,
		ProjectName: "Alpha Studio",
	}, true, nil)
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, projectKey).
		Return(resolvedChatTitleSettings(true, "pi-fast", "haiku", "low", "Project guide", projectKey), nil)
	var gotPrompt domaintextgen.Prompt
	runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, p domaintextgen.Prompt) (domaintextgen.Completion, error) {
			gotPrompt = p
			return domaintextgen.Completion{
				Text:    "Title: **Fix retry bug.**",
				Backend: "pi-fast",
			}, nil
		})
	repo.EXPECT().ApplyGeneratedTitle(gomock.Any(), "task-1", "Fix retry bug").Return(true, nil)
	notified := make(chan []string, 1)
	live.EXPECT().NotifyTasksChanged([]string{"task-1"}).Do(func(ids []string) {
		notified <- ids
	})

	// Act by triggering initial title generation (including a duplicate trigger that must be ignored).
	svc.TriggerInitialTitle("task-1", 2)
	svc.TriggerInitialTitle("task-1", 2)
	require.Equal(t, []string{"task-1"}, <-notified)
	require.NoError(t, svc.Close())

	// Assert prompt redaction, project framing, and diagnostic clearing after the generated title committed.
	require.Equal(t, "pi-fast", gotPrompt.Backend)
	require.Equal(t, mo.Some("haiku"), gotPrompt.Model)
	require.Equal(t, mo.Some("low"), gotPrompt.Thinking)
	require.Contains(t, gotPrompt.SystemPrompt, `"Alpha Studio"`)
	require.Contains(t, gotPrompt.SystemPrompt, "Project guide")
	require.Contains(t, gotPrompt.Input, "<first_user_prompt>")
	require.Contains(t, gotPrompt.Input, texthygiene.ProtocolOmitted)
	require.Contains(t, gotPrompt.Input, texthygiene.BinaryOmitted)
	require.Contains(t, gotPrompt.Input, "Inspect ")
	require.Contains(t, gotPrompt.Input, " here")
	require.Contains(t, gotPrompt.Input, "[image attached]")
	require.NotContains(t, gotPrompt.Input, "sfo_token123")
	require.NotContains(t, gotPrompt.Input, inlineMediaPayload)
	require.NotContains(t, gotPrompt.Input, mixedInlineMediaPayload)
	require.NotContains(t, gotPrompt.Input, mixedInlineToken)
	require.NotContains(t, gotPrompt.Input, rawBase64)
	require.True(t, diag.Get().IsNone())
}

// TestTriggerInitialTitleSkipsImageOnlyAndNonFallback verifies unusable prompts and manual titles exit quietly.
func TestTriggerInitialTitleSkipsImageOnlyAndNonFallback(t *testing.T) {
	t.Parallel()
	// Arrange one image-only prompt and one already-manual chat.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	cfg := NewMockSettingsReader(ctrl)
	runner := NewMockTextRunner(ctrl)
	live := NewMockLiveNotifier(ctrl)
	diag := NewDiagnostics()
	svc := New(repo, cfg, runner, live, diag)

	enabledGlobal := resolvedChatTitleSettings(true, "", "", "", domainchattitle.DefaultInstructions, mo.None[string]())
	imgLoaded := make(chan struct{})
	manualLoaded := make(chan struct{})
	imgResolved := make(chan struct{})
	resolveCount := atomic.Int32{}
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
		DoAndReturn(func(_ context.Context, _ settings.Namespace, _ mo.Option[string]) (settings.ResolvedNamespace, error) {
			if resolveCount.Add(1) == 3 {
				close(imgResolved)
			}
			return enabledGlobal, nil
		}).
		Times(3)
	repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-img", int64(1)).
		DoAndReturn(func(_ context.Context, _ string, _ int64) (PromptRecord, bool, error) {
			close(imgLoaded)
			return PromptRecord{
				TaskID:      "task-img",
				TitleSource: chat.TitleSourceFallback,
				Body:        "   ",
				ImageCount:  2,
				ProjectKey:  mo.None[string](),
				ProjectName: "",
			}, true, nil
		})
	repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-manual", int64(1)).
		DoAndReturn(func(_ context.Context, _ string, _ int64) (PromptRecord, bool, error) {
			close(manualLoaded)
			return PromptRecord{
				TaskID:      "task-manual",
				TitleSource: chat.TitleSourceManual,
				Body:        "Real prompt",
				ImageCount:  0,
				ProjectKey:  mo.None[string](),
				ProjectName: "",
			}, true, nil
		})

	// Act by triggering both tasks, waiting for their expected repository/settings reads, then draining.
	svc.TriggerInitialTitle("task-img", 1)
	svc.TriggerInitialTitle("task-manual", 1)
	<-imgLoaded
	<-manualLoaded
	<-imgResolved
	svc.wg.Wait()
	require.NoError(t, svc.Close())

	// Assert runner was never called and no diagnostic was recorded.
	require.True(t, diag.Get().IsNone())
}

// TestTriggerInitialTitleConcurrencyCapAndQueuedSettingsCoherence checks max 2 workers and post-wait settings re-read.
func TestTriggerInitialTitleConcurrencyCapAndQueuedSettingsCoherence(t *testing.T) {
	t.Parallel()
	// Arrange 4 tasks: 2 running concurrently, 1 queued whose settings get disabled, 1 queued whose settings update.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	cfg := NewMockSettingsReader(ctrl)
	runner := NewMockTextRunner(ctrl)
	live := NewMockLiveNotifier(ctrl)
	diag := NewDiagnostics()
	svc := New(repo, cfg, runner, live, diag)

	var active, peak atomic.Int32
	startedTwo := make(chan struct{})
	releaseFirstTwo := make(chan struct{})
	var startedCount atomic.Int32

	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
		Return(resolvedChatTitleSettings(true, "", "m1", "", "G1", mo.None[string]()), nil).AnyTimes()

	for _, id := range []string{"t1", "t2", "t3-disabled", "t4-updated"} {
		key := mo.Some("p_" + id)
		repo.EXPECT().LoadFirstPrompt(gomock.Any(), id, int64(1)).Return(PromptRecord{
			TaskID:      id,
			TitleSource: chat.TitleSourceFallback,
			Body:        "Prompt for " + id,
			ImageCount:  0,
			ProjectKey:  key,
			ProjectName: id,
		}, true, nil).MaxTimes(1)
	}

	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.Some("p_t1")).
		Return(resolvedChatTitleSettings(true, "", "m1", "", "G1", mo.Some("p_t1")), nil)
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.Some("p_t2")).
		Return(resolvedChatTitleSettings(true, "", "m1", "", "G1", mo.Some("p_t2")), nil)
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.Some("p_t3-disabled")).
		Return(resolvedChatTitleSettings(false, "", "m1", "", "G1", mo.Some("p_t3-disabled")), nil)
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.Some("p_t4-updated")).
		Return(resolvedChatTitleSettings(true, "codex", "m2", "high", "Updated", mo.Some("p_t4-updated")), nil)

	t4Done := make(chan struct{})
	runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, p domaintextgen.Prompt) (domaintextgen.Completion, error) {
			cur := active.Add(1)
			for {
				prev := peak.Load()
				if cur <= prev || peak.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer active.Add(-1)

			if strings.Contains(p.Input, "t1") || strings.Contains(p.Input, "t2") {
				if startedCount.Add(1) == 2 {
					close(startedTwo)
				}
				<-releaseFirstTwo
				return domaintextgen.Completion{
					Text:    "Done first wave",
					Backend: "pi",
				}, nil
			}
			require.Equal(t, "codex", p.Backend)
			require.Equal(t, mo.Some("m2"), p.Model)
			require.Equal(t, mo.Some("high"), p.Thinking)
			require.Contains(t, p.SystemPrompt, "Updated")
			return domaintextgen.Completion{
				Text:    "Done updated",
				Backend: "codex",
			}, nil
		}).Times(3)

	repo.EXPECT().ApplyGeneratedTitle(gomock.Any(), "t1", "Done first wave").Return(true, nil)
	repo.EXPECT().ApplyGeneratedTitle(gomock.Any(), "t2", "Done first wave").Return(true, nil)
	repo.EXPECT().ApplyGeneratedTitle(gomock.Any(), "t4-updated", "Done updated").Return(true, nil)
	live.EXPECT().NotifyTasksChanged([]string{"t1"})
	live.EXPECT().NotifyTasksChanged([]string{"t2"})
	live.EXPECT().NotifyTasksChanged([]string{"t4-updated"}).Do(func([]string) { close(t4Done) })

	// Act by filling both slots, queueing two more tasks, then releasing the first wave.
	svc.TriggerInitialTitle("t1", 1)
	svc.TriggerInitialTitle("t2", 1)
	<-startedTwo
	svc.TriggerInitialTitle("t3-disabled", 1)
	svc.TriggerInitialTitle("t4-updated", 1)
	close(releaseFirstTwo)
	<-t4Done
	svc.wg.Wait()
	require.NoError(t, svc.Close())

	// Assert peak concurrency never exceeded maxConcurrent (2).
	require.LessOrEqual(t, peak.Load(), int32(maxConcurrent))
}

// TestCancelTaskSilentOnRename verifies CancelTask aborts an in-flight generation without recording a failure.
// TestCancelTaskSilentOnRename verifies canceling an in-flight generation suppresses diagnostics and writes
// whether Generate returns a cancellation error or an empty nil-error completion.
func TestCancelTaskSilentOnRename(t *testing.T) {
	t.Parallel()
	// Arrange both canceled-error and late nil-error empty-completion variants.
	variants := []struct {
		name string
		run  func(ctx context.Context) (domaintextgen.Completion, error)
	}{
		{
			name: "context canceled error",
			run: func(ctx context.Context) (domaintextgen.Completion, error) {
				return domaintextgen.Completion{
					Text:    "",
					Backend: "pi",
				}, ctx.Err()
			},
		},
		{
			name: "empty nil-error completion after cancel",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				return domaintextgen.Completion{
					Text:    "",
					Backend: "agy",
				}, nil
			},
		},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange one in-flight generation that blocks until its context cancels.
			ctrl := gomock.NewController(t)
			repo := NewMockRepository(ctrl)
			cfg := NewMockSettingsReader(ctrl)
			runner := NewMockTextRunner(ctrl)
			live := NewMockLiveNotifier(ctrl)
			diag := NewDiagnostics()
			svc := New(repo, cfg, runner, live, diag)

			enabled := resolvedChatTitleSettings(
				true, "", "", "", domainchattitle.DefaultInstructions, mo.None[string](),
			)
			cfg.EXPECT().
				Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
				Return(enabled, nil).
				Times(2)
			repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-rename", int64(1)).Return(PromptRecord{
				TaskID:      "task-rename",
				TitleSource: chat.TitleSourceFallback,
				Body:        "Rename me",
				ImageCount:  0,
				ProjectKey:  mo.None[string](),
				ProjectName: "",
			}, true, nil)
			inGenerate := make(chan struct{})
			runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, _ domaintextgen.Prompt) (domaintextgen.Completion, error) {
					close(inGenerate)
					<-ctx.Done()
					return tc.run(ctx)
				})

			// Act by canceling the task while Generate is running, then closing the service.
			svc.TriggerInitialTitle("task-rename", 1)
			<-inGenerate
			svc.CancelTask("task-rename")
			require.NoError(t, svc.Close())

			// Assert no failure was recorded and ApplyGeneratedTitle was never called.
			require.True(t, diag.Get().IsNone())
		})
	}
}

// TestFailureClassificationsAndStatus verifies Diagnostics recording across runner and output failures.
func TestFailureClassificationsAndStatus(t *testing.T) {
	t.Parallel()
	// Arrange a fixed clock and short timeout on Service.
	fixedNow := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	const outerTimeout = 25 * time.Millisecond
	cases := []struct {
		name        string
		run         func(ctx context.Context) (domaintextgen.Completion, error)
		wantKind    domainchattitle.FailureKind
		wantBackend mo.Option[string]
		wantDetail  string
		wantTimeout time.Duration
	}{
		{
			name: "no backend",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				return domaintextgen.Completion{
					Text:    "",
					Backend: "codex",
				}, domaintextgen.ErrNoBackend
			},
			wantKind:    domainchattitle.FailureNoBackend,
			wantBackend: mo.Some("codex"),
			wantDetail:  "",
			wantTimeout: 0,
		},
		{
			name: "outer deadline timeout with stderr",
			run: func(ctx context.Context) (domaintextgen.Completion, error) {
				<-ctx.Done()
				cmdErr := &domaintextgen.CommandError{
					Cause:      ctx.Err(),
					Diagnostic: "",
					Stderr:     "provider slow",
				}
				return domaintextgen.Completion{
					Text:    "",
					Backend: "pi",
				}, cmdErr
			},
			wantKind:    domainchattitle.FailureTimedOut,
			wantBackend: mo.Some("pi"),
			wantDetail:  "provider slow",
			wantTimeout: outerTimeout,
		},
		{
			name: "inner deadline timeout reports zero outer timeout and preserves stderr",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				cmdErr := &domaintextgen.CommandError{
					Cause:      errors.Join(errors.New("ACP initialize timed out"), context.DeadlineExceeded),
					Diagnostic: "",
					Stderr:     "waiting for auth",
				}
				return domaintextgen.Completion{
					Text:    "",
					Backend: "agy",
				}, cmdErr
			},
			wantKind:    domainchattitle.FailureTimedOut,
			wantBackend: mo.Some("agy"),
			wantDetail:  "waiting for auth",
			wantTimeout: 0,
		},
		{
			name: "empty normalized output",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				return domaintextgen.Completion{
					Text:    "New chat",
					Backend: "agy",
				}, nil
			},
			wantKind:    domainchattitle.FailureEmptyOutput,
			wantBackend: mo.Some("agy"),
			wantDetail:  "",
			wantTimeout: 0,
		},
		{
			name: "emphasized placeholder keeps fallback and records empty output",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				return domaintextgen.Completion{
					Text:    "*Untitled*",
					Backend: "agy",
				}, nil
			},
			wantKind:    domainchattitle.FailureEmptyOutput,
			wantBackend: mo.Some("agy"),
			wantDetail:  "",
			wantTimeout: 0,
		},
		{
			name: "command error preserves stderr",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				cmdErr := &domaintextgen.CommandError{
					Cause:      errors.New("exit status 1"),
					Diagnostic: "",
					Stderr:     "quota exceeded",
				}
				return domaintextgen.Completion{
					Text:    "",
					Backend: "codex",
				}, cmdErr
			},
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("codex"),
			wantDetail:  "quota exceeded",
			wantTimeout: 0,
		},
		{
			name: "rpc provider diagnostic without stderr strips internal wrapper",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				cmdErr := &domaintextgen.CommandError{
					Cause:      errors.New("request ACP session/prompt: JSON-RPC error -32000: Provider unavailable"),
					Diagnostic: "Provider unavailable",
					Stderr:     "",
				}
				return domaintextgen.Completion{
					Text:    "",
					Backend: "acp-generic",
				}, cmdErr
			},
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("acp-generic"),
			wantDetail:  "Provider unavailable",
			wantTimeout: 0,
		},
		{
			name: "rpc provider diagnostic combined with distinct startup stderr",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				cmdErr := &domaintextgen.CommandError{
					Cause:      errors.New("request ACP session/prompt: JSON-RPC error -32000: Provider unavailable"),
					Diagnostic: "Provider unavailable",
					Stderr:     "Startup warning",
				}
				return domaintextgen.Completion{
					Text:    "",
					Backend: "acp-generic",
				}, cmdErr
			},
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("acp-generic"),
			wantDetail:  "Provider unavailable\nStartup warning",
			wantTimeout: 0,
		},
		{
			name: "provider diagnostic and stderr deduplicated when overlapping",
			run: func(_ context.Context) (domaintextgen.Completion, error) {
				cmdErr := &domaintextgen.CommandError{
					Cause:      errors.New("⚠ Verification Required\nVerification URL: https://verify.example.test"),
					Diagnostic: "⚠ Verification Required\nVerification URL: https://verify.example.test",
					Stderr:     "Verification Required",
				}
				return domaintextgen.Completion{
					Text:    "",
					Backend: "agy",
				}, cmdErr
			},
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("agy"),
			wantDetail:  "⚠ Verification Required\nVerification URL: https://verify.example.test",
			wantTimeout: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange one failing title generation attempt and status reader.
			ctrl := gomock.NewController(t)
			repo := NewMockRepository(ctrl)
			cfg := NewMockSettingsReader(ctrl)
			runner := NewMockTextRunner(ctrl)
			live := NewMockLiveNotifier(ctrl)
			diag := NewDiagnostics()
			svc := New(repo, cfg, runner, live, diag)
			svc.timeout = outerTimeout
			svc.now = func() time.Time { return fixedNow }

			enabled := resolvedChatTitleSettings(
				true,
				"",
				"",
				"",
				domainchattitle.DefaultInstructions,
				mo.None[string](),
			)
			cfg.EXPECT().
				Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
				Return(enabled, nil).
				Times(2)
			repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-err", int64(1)).Return(PromptRecord{
				TaskID:      "task-err",
				TitleSource: chat.TitleSourceFallback,
				Body:        "Trigger failure",
				ImageCount:  0,
				ProjectKey:  mo.None[string](),
				ProjectName: "",
			}, true, nil)
			recorded := make(chan struct{})
			runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, _ domaintextgen.Prompt) (domaintextgen.Completion, error) {
					defer close(recorded)
					return tc.run(ctx)
				})
			runner.EXPECT().Backends(gomock.Any()).Return([]domaintextgen.Backend{
				{Name: "pi", Available: true, Diagnostic: mo.None[string]()},
			})

			// Act by running the attempt and waiting for the worker to finish via a short Close after completion.
			svc.TriggerInitialTitle("task-err", 1)
			<-recorded
			// Wait for the worker goroutine to record diagnostics before calling BeginShutdown/Close.
			require.Eventually(t, func() bool { return diag.Get().IsSome() }, time.Second, 5*time.Millisecond)
			status := svc.ChatTitleStatus(t.Context())
			require.NoError(t, svc.Close())

			// Assert status exposes eligible backends, single-source prompt template, and classified failure.
			require.Len(t, status.Backends, 1)
			require.Equal(t, domainchattitle.ProjectPlaceholder, status.PromptTemplate.ProjectPlaceholder)
			failure, ok := status.LastFailure.Get()
			require.True(t, ok)
			require.Equal(t, tc.wantKind, failure.Kind)
			require.Equal(t, tc.wantBackend, failure.Backend)
			require.Equal(t, tc.wantDetail, failure.Detail)
			require.Equal(t, tc.wantTimeout, failure.Timeout)
			require.Equal(t, fixedNow, failure.OccurredAt)
		})
	}
}

// TestBeginShutdownRejectsNewTriggersAndDrains verifies shutdown cancels running work and blocks new triggers.
func TestBeginShutdownRejectsNewTriggersAndDrains(t *testing.T) {
	t.Parallel()
	// Arrange one active generation blocked on context cancellation.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	cfg := NewMockSettingsReader(ctrl)
	runner := NewMockTextRunner(ctrl)
	live := NewMockLiveNotifier(ctrl)
	diag := NewDiagnostics()
	svc := New(repo, cfg, runner, live, diag)

	enabled := resolvedChatTitleSettings(true, "", "", "", domainchattitle.DefaultInstructions, mo.None[string]())
	cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).Return(enabled, nil).Times(2)
	repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-drain", int64(1)).Return(PromptRecord{
		TaskID:      "task-drain",
		TitleSource: chat.TitleSourceFallback,
		Body:        "Drain test",
		ImageCount:  0,
		ProjectKey:  mo.None[string](),
		ProjectName: "",
	}, true, nil)
	inGenerate := make(chan struct{})
	exited := make(chan struct{})
	runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ domaintextgen.Prompt) (domaintextgen.Completion, error) {
			close(inGenerate)
			<-ctx.Done()
			close(exited)
			return domaintextgen.Completion{}, ctx.Err()
		})

	// Act by shutting down while in flight and attempting a post-shutdown trigger.
	svc.TriggerInitialTitle("task-drain", 1)
	<-inGenerate
	svc.BeginShutdown()
	svc.TriggerInitialTitle("task-after-shutdown", 1)
	require.NoError(t, svc.Close())

	// Assert the running goroutine exited cleanly and recorded no spurious failure.
	<-exited
	require.True(t, diag.Get().IsNone())
}
