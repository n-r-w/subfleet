//go:build !integration

package chattitle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	synctest.Test(t, func(t *testing.T) {
		// Arrange a service whose global chat.title settings are disabled.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		cfg := NewMockSettingsReader(ctrl)
		runner := NewMockTextRunner(ctrl)
		live := NewMockLiveNotifier(ctrl)
		diag := NewDiagnostics()
		svc := New(repo, cfg, runner, live, diag)

		cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
			Return(resolvedChatTitleSettings(
				false,
				"",
				"",
				"",
				domainchattitle.DefaultInstructions,
				mo.None[string](),
			), nil)

		// Act by triggering generation, waiting for preflight completion, and closing.
		svc.TriggerInitialTitle("task-disabled", 1)
		synctest.Wait()
		svc.Close()

		// Assert no repository prompt load, runner invocation, or failure diagnostic occurred.
		require.True(t, diag.Get().IsNone())
	})
}

// TestTriggerInitialTitleSuccessClearsDiagnosticsAndNotifiesLive verifies full happy path, redaction, and dedup.
func TestTriggerInitialTitleSuccessClearsDiagnosticsAndNotifiesLive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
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
			TitleSource: chat.TitleSourceFallback,
			Body:        rawBody,
			ImageCount:  1,
			ProjectKey:  projectKey,
			ProjectName: "Alpha Studio",
		}, true, nil)
		cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, projectKey).
			Return(resolvedChatTitleSettings(true, "pi-fast", "haiku", "low", "Project guide", projectKey), nil)

		releaseGenerate := make(chan struct{})
		var gotPrompt domaintextgen.Prompt
		runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, p domaintextgen.Prompt) (domaintextgen.Completion, error) {
				gotPrompt = p
				<-releaseGenerate
				return domaintextgen.Completion{
					Text:    "Title: **Fix retry bug.**",
					Backend: "pi-fast",
				}, nil
			})
		repo.EXPECT().ApplyGeneratedTitle(gomock.Any(), "task-1", "Fix retry bug").Return(true, nil)
		live.EXPECT().NotifyTasksChanged([]string{"task-1"}).Times(1)

		// Act by triggering initial title generation, holding it in-flight across a duplicate trigger, then releasing.
		svc.TriggerInitialTitle("task-1", 2)
		synctest.Wait()
		svc.TriggerInitialTitle("task-1", 2)
		close(releaseGenerate)
		synctest.Wait()
		svc.Close()

		// Assert prompt redaction, project framing, active deduplication, and diagnostic clearing after commit.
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
	})
}

// TestTriggerInitialTitleSkipsImageOnlyAndNonFallback verifies unusable prompts and manual titles exit quietly.
func TestTriggerInitialTitleSkipsImageOnlyAndNonFallback(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange one image-only prompt and one already-manual chat.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		cfg := NewMockSettingsReader(ctrl)
		runner := NewMockTextRunner(ctrl)
		live := NewMockLiveNotifier(ctrl)
		diag := NewDiagnostics()
		svc := New(repo, cfg, runner, live, diag)

		enabledGlobal := resolvedChatTitleSettings(
			true, "", "", "", domainchattitle.DefaultInstructions, mo.None[string](),
		)
		cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
			Return(enabledGlobal, nil).Times(3)
		repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-img", int64(1)).
			Return(PromptRecord{
				TitleSource: chat.TitleSourceFallback,
				Body:        "   ",
				ImageCount:  2,
				ProjectKey:  mo.None[string](),
				ProjectName: "",
			}, true, nil)
		repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-manual", int64(1)).
			Return(PromptRecord{
				TitleSource: chat.TitleSourceManual,
				Body:        "Real prompt",
				ImageCount:  0,
				ProjectKey:  mo.None[string](),
				ProjectName: "",
			}, true, nil)

		// Act by triggering both tasks and waiting for both workers to settle.
		svc.TriggerInitialTitle("task-img", 1)
		svc.TriggerInitialTitle("task-manual", 1)
		synctest.Wait()
		svc.Close()

		// Assert runner was never called and no diagnostic was recorded.
		require.True(t, diag.Get().IsNone())
	})
}

// TestTriggerInitialTitleConcurrencyCapAndQueuedSettingsCoherence checks max 2 workers and post-wait settings re-read.
func TestTriggerInitialTitleConcurrencyCapAndQueuedSettingsCoherence(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange 4 tasks: 2 occupying both slots, plus 2 queued tasks whose effective settings change before release.
		const expectedSlotLimit = 2
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		cfg := NewMockSettingsReader(ctrl)
		runner := NewMockTextRunner(ctrl)
		live := NewMockLiveNotifier(ctrl)
		diag := NewDiagnostics()
		svc := New(repo, cfg, runner, live, diag)

		var (
			active       atomic.Int32
			peak         atomic.Int32
			startedCount atomic.Int32
			queuedLoads  atomic.Int32
			settingsMu   sync.Mutex
			t3Enabled    = true
			t4Prefs      = resolvedChatTitleSettings(true, "", "m1", "", "G1", mo.Some("p_t4-updated"))
			promptMu     sync.Mutex
			t4Prompt     mo.Option[domaintextgen.Prompt]
		)
		releaseFirstTwo := make(chan struct{})

		cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
			Return(resolvedChatTitleSettings(true, "", "m1", "", "G1", mo.None[string]()), nil).AnyTimes()

		for _, id := range []string{"t1", "t2"} {
			key := mo.Some("p_" + id)
			repo.EXPECT().LoadFirstPrompt(gomock.Any(), id, int64(1)).Return(PromptRecord{
				TitleSource: chat.TitleSourceFallback,
				Body:        "Prompt for " + id,
				ImageCount:  0,
				ProjectKey:  key,
				ProjectName: id,
			}, true, nil)
			cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, key).
				Return(resolvedChatTitleSettings(true, "", "m1", "", "G1", key), nil)
		}
		for _, id := range []string{"t3-disabled", "t4-updated"} {
			key := mo.Some("p_" + id)
			repo.EXPECT().LoadFirstPrompt(gomock.Any(), id, int64(1)).DoAndReturn(
				func(_ context.Context, _ string, _ int64) (PromptRecord, bool, error) {
					queuedLoads.Add(1)
					return PromptRecord{
						TitleSource: chat.TitleSourceFallback,
						Body:        "Prompt for " + id,
						ImageCount:  0,
						ProjectKey:  key,
						ProjectName: id,
					}, true, nil
				},
			)
		}
		cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.Some("p_t3-disabled")).DoAndReturn(
			func(_ context.Context, _ settings.Namespace, projectKey mo.Option[string]) (settings.ResolvedNamespace, error) {
				settingsMu.Lock()
				enabled := t3Enabled
				settingsMu.Unlock()
				return resolvedChatTitleSettings(enabled, "", "m1", "", "G1", projectKey), nil
			},
		)
		cfg.EXPECT().Resolve(gomock.Any(), domainchattitle.Namespace, mo.Some("p_t4-updated")).DoAndReturn(
			func(_ context.Context, _ settings.Namespace, _ mo.Option[string]) (settings.ResolvedNamespace, error) {
				settingsMu.Lock()
				resolved := t4Prefs
				settingsMu.Unlock()
				return resolved, nil
			},
		)

		runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, p domaintextgen.Prompt) (domaintextgen.Completion, error) {
				startedCount.Add(1)
				cur := active.Add(1)
				for {
					prev := peak.Load()
					if cur <= prev || peak.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer active.Add(-1)

				if strings.Contains(p.Input, "t1") || strings.Contains(p.Input, "t2") {
					<-releaseFirstTwo
					return domaintextgen.Completion{
						Text:    "Done first wave",
						Backend: "pi",
					}, nil
				}
				promptMu.Lock()
				t4Prompt = mo.Some(p)
				promptMu.Unlock()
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
		live.EXPECT().NotifyTasksChanged([]string{"t4-updated"})

		// Act by filling both slots, queueing two more tasks, asserting queueing at quiescence, then updating settings.
		svc.TriggerInitialTitle("t1", 1)
		svc.TriggerInitialTitle("t2", 1)
		synctest.Wait()
		require.Equal(t, int32(expectedSlotLimit), startedCount.Load())

		svc.TriggerInitialTitle("t3-disabled", 1)
		svc.TriggerInitialTitle("t4-updated", 1)
		synctest.Wait()

		// Assert queued workers blocked before prompt loading while both slots remain occupied.
		require.Equal(t, int32(expectedSlotLimit), startedCount.Load())
		require.Equal(t, int32(0), queuedLoads.Load())

		// Act by changing effective settings while queued, then releasing the first wave and draining.
		settingsMu.Lock()
		t3Enabled = false
		t4Prefs = resolvedChatTitleSettings(true, "codex", "m2", "high", "Updated", mo.Some("p_t4-updated"))
		settingsMu.Unlock()
		close(releaseFirstTwo)
		synctest.Wait()
		svc.Close()

		// Assert peak concurrency respected the limit of 2 and the queued task saw the updated coherent settings.
		require.Equal(t, int32(expectedSlotLimit), peak.Load())
		captured, ok := t4Prompt.Get()
		require.True(t, ok)
		require.Equal(t, "codex", captured.Backend)
		require.Equal(t, mo.Some("m2"), captured.Model)
		require.Equal(t, mo.Some("high"), captured.Thinking)
		require.Contains(t, captured.SystemPrompt, "Updated")
	})
}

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
			synctest.Test(t, func(t *testing.T) {
				// Arrange one in-flight generation that records context cancellation independently of Close.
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
					TitleSource: chat.TitleSourceFallback,
					Body:        "Rename me",
					ImageCount:  0,
					ProjectKey:  mo.None[string](),
					ProjectName: "",
				}, true, nil)

				var sawCancel atomic.Bool
				runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
					DoAndReturn(func(ctx context.Context, _ domaintextgen.Prompt) (domaintextgen.Completion, error) {
						<-ctx.Done()
						sawCancel.Store(true)
						return tc.run(ctx)
					})

				// Act by starting the task, waiting until Generate blocks, then canceling before Close.
				svc.TriggerInitialTitle("task-rename", 1)
				synctest.Wait()
				svc.CancelTask("task-rename")
				synctest.Wait()

				// Assert CancelTask itself canceled Generate before Close, with no diagnostic or title write.
				require.True(t, sawCancel.Load())
				svc.Close()
				require.True(t, diag.Get().IsNone())
			})
		})
	}
}

// TestClassifyFailure checks direct failure classification across no-backend, timeout, and command diagnostics.
func TestClassifyFailure(t *testing.T) {
	t.Parallel()
	// Arrange a fixed timestamp, outer timeout, active context, and expired deadline context.
	fixedNow := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	const outerTimeout = 45 * time.Second
	expiredCtx, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()

	cases := []struct {
		name        string
		genCtx      context.Context
		err         error
		backend     string
		wantKind    domainchattitle.FailureKind
		wantBackend mo.Option[string]
		wantDetail  string
		wantTimeout time.Duration
	}{
		{
			name:        "bare no backend leaves detail empty",
			genCtx:      t.Context(),
			err:         domaintextgen.ErrNoBackend,
			backend:     "",
			wantKind:    domainchattitle.FailureNoBackend,
			wantBackend: mo.None[string](),
			wantDetail:  "",
			wantTimeout: 0,
		},
		{
			name:   "explicit no backend reads structured CommandError diagnostic",
			genCtx: t.Context(),
			err: &domaintextgen.CommandError{
				Cause:      fmt.Errorf("arbitrary wrapper: %w", domaintextgen.ErrNoBackend),
				Diagnostic: `text generation backend "codex" is unavailable`,
				Stderr:     "",
			},
			backend:     "codex",
			wantKind:    domainchattitle.FailureNoBackend,
			wantBackend: mo.Some("codex"),
			wantDetail:  `text generation backend "codex" is unavailable`,
			wantTimeout: 0,
		},
		{
			name:   "outer deadline timeout reports configured duration and stderr",
			genCtx: expiredCtx,
			err: &domaintextgen.CommandError{
				Cause:      context.DeadlineExceeded,
				Diagnostic: "",
				Stderr:     "provider slow",
			},
			backend:     "pi",
			wantKind:    domainchattitle.FailureTimedOut,
			wantBackend: mo.Some("pi"),
			wantDetail:  "provider slow",
			wantTimeout: outerTimeout,
		},
		{
			name:   "inner deadline timeout omits outer timeout and preserves stderr",
			genCtx: t.Context(),
			err: &domaintextgen.CommandError{
				Cause:      errors.Join(errors.New("ACP initialize timed out"), context.DeadlineExceeded),
				Diagnostic: "",
				Stderr:     "waiting for auth",
			},
			backend:     "agy",
			wantKind:    domainchattitle.FailureTimedOut,
			wantBackend: mo.Some("agy"),
			wantDetail:  "waiting for auth",
			wantTimeout: 0,
		},
		{
			name:   "command error preserves stderr",
			genCtx: t.Context(),
			err: &domaintextgen.CommandError{
				Cause:      errors.New("exit status 1"),
				Diagnostic: "",
				Stderr:     "quota exceeded",
			},
			backend:     "codex",
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("codex"),
			wantDetail:  "quota exceeded",
			wantTimeout: 0,
		},
		{
			name:   "rpc provider diagnostic without stderr strips internal wrapper",
			genCtx: t.Context(),
			err: &domaintextgen.CommandError{
				Cause:      errors.New("request ACP session/prompt: JSON-RPC error -32000: Provider unavailable"),
				Diagnostic: "Provider unavailable",
				Stderr:     "",
			},
			backend:     "acp-generic",
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("acp-generic"),
			wantDetail:  "Provider unavailable",
			wantTimeout: 0,
		},
		{
			name:   "rpc provider diagnostic combined with distinct startup stderr",
			genCtx: t.Context(),
			err: &domaintextgen.CommandError{
				Cause:      errors.New("request ACP session/prompt: JSON-RPC error -32000: Provider unavailable"),
				Diagnostic: "Provider unavailable",
				Stderr:     "Startup warning",
			},
			backend:     "acp-generic",
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("acp-generic"),
			wantDetail:  "Provider unavailable\nStartup warning",
			wantTimeout: 0,
		},
		{
			name:   "overlapping provider diagnostic and stderr deduplicated",
			genCtx: t.Context(),
			err: &domaintextgen.CommandError{
				Cause:      errors.New("⚠ Verification Required\nVerification URL: https://verify.example.test"),
				Diagnostic: "⚠ Verification Required\nVerification URL: https://verify.example.test",
				Stderr:     "Verification Required",
			},
			backend:     "agy",
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("agy"),
			wantDetail:  "⚠ Verification Required\nVerification URL: https://verify.example.test",
			wantTimeout: 0,
		},
		{
			name:        "plain error falls back to error message",
			genCtx:      t.Context(),
			err:         errors.New("spawn failed"),
			backend:     "pi",
			wantKind:    domainchattitle.FailureCommand,
			wantBackend: mo.Some("pi"),
			wantDetail:  "spawn failed",
			wantTimeout: 0,
		},
	}

	for _, tc := range cases {
		// Act by classifying each failure directly.
		got := classifyFailure(tc.genCtx, tc.err, tc.backend, outerTimeout, fixedNow)

		// Assert typed classification, attribution, diagnostic detail, timeout, and timestamp.
		require.Equal(t, domainchattitle.Failure{
			Kind:       tc.wantKind,
			Backend:    tc.wantBackend,
			Detail:     tc.wantDetail,
			Timeout:    tc.wantTimeout,
			OccurredAt: fixedNow,
		}, got, tc.name)
	}
}

// TestWorkerFailureRecordingAndStatus verifies outer timeout, empty output, and runner failure wiring into status.
func TestWorkerFailureRecordingAndStatus(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name        string
		run         func(ctx context.Context) (domaintextgen.Completion, error)
		wantKind    domainchattitle.FailureKind
		wantBackend mo.Option[string]
		wantDetail  string
		wantTimeout time.Duration
	}{
		{
			name: "outer worker timeout expires and records configured duration",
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
			wantTimeout: generationTimeout,
		},
		{
			name: "unusable normalized output records empty output failure",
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
			name: "runner failure records command diagnostic and exposes backends and template",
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange one failing title generation attempt and status reader under virtual time.
				ctrl := gomock.NewController(t)
				repo := NewMockRepository(ctrl)
				cfg := NewMockSettingsReader(ctrl)
				runner := NewMockTextRunner(ctrl)
				live := NewMockLiveNotifier(ctrl)
				diag := NewDiagnostics()
				svc := New(repo, cfg, runner, live, diag)
				svc.now = func() time.Time { return fixedNow }

				enabled := resolvedChatTitleSettings(
					true, "", "", "", domainchattitle.DefaultInstructions, mo.None[string](),
				)
				cfg.EXPECT().
					Resolve(gomock.Any(), domainchattitle.Namespace, mo.None[string]()).
					Return(enabled, nil).
					Times(2)
				repo.EXPECT().LoadFirstPrompt(gomock.Any(), "task-err", int64(1)).Return(PromptRecord{
					TitleSource: chat.TitleSourceFallback,
					Body:        "Trigger failure",
					ImageCount:  0,
					ProjectKey:  mo.None[string](),
					ProjectName: "",
				}, true, nil)
				runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
					DoAndReturn(func(ctx context.Context, _ domaintextgen.Prompt) (domaintextgen.Completion, error) {
						return tc.run(ctx)
					})
				runner.EXPECT().Backends(gomock.Any()).Return([]domaintextgen.Backend{
					{
						Name:              "pi",
						Available:         true,
						Diagnostic:        mo.None[string](),
						DisplayDiagnostic: mo.None[string](),
					},
				})

				// Act by triggering the worker, letting virtual time expire any deadline, and reading status.
				svc.TriggerInitialTitle("task-err", 1)
				svc.wg.Wait()
				status := svc.ChatTitleStatus(t.Context())
				svc.Close()

				// Assert status exposes eligible backends, single-source prompt template, and recorded failure.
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
		})
	}
}

// TestBeginShutdownRejectsNewTriggersAndDrains verifies shutdown cancels work, rejects triggers, and drains Close.
func TestBeginShutdownRejectsNewTriggersAndDrains(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange one active generation gated after context cancellation so Close must wait for worker exit.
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
			TitleSource: chat.TitleSourceFallback,
			Body:        "Drain test",
			ImageCount:  0,
			ProjectKey:  mo.None[string](),
			ProjectName: "",
		}, true, nil)
		allowExit := make(chan struct{})
		var sawCancel atomic.Bool
		runner.EXPECT().Generate(gomock.Any(), gomock.Any()).
			DoAndReturn(func(ctx context.Context, _ domaintextgen.Prompt) (domaintextgen.Completion, error) {
				<-ctx.Done()
				sawCancel.Store(true)
				<-allowExit
				return domaintextgen.Completion{}, ctx.Err()
			})

		// Act by beginning shutdown while in flight, rejecting a new trigger, and starting Close while exit is gated.
		svc.TriggerInitialTitle("task-drain", 1)
		synctest.Wait()
		svc.BeginShutdown()
		svc.TriggerInitialTitle("task-after-shutdown", 1)
		closeDone := make(chan struct{})
		go func() {
			svc.Close()
			close(closeDone)
		}()
		synctest.Wait()

		// Assert shutdown canceled Generate and Close remains blocked until the worker exits.
		require.True(t, sawCancel.Load())
		select {
		case <-closeDone:
			t.Fatal("Close returned before active worker exited")
		default:
		}

		// Act by releasing the worker exit gate.
		close(allowExit)
		synctest.Wait()

		// Assert Close returned cleanly and recorded no spurious failure.
		<-closeDone
		require.True(t, diag.Get().IsNone())
	})
}
