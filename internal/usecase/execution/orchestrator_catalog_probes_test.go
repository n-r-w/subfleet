//go:build !integration

package execution

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// TestFixedLiveModelSelectionAcrossSendAndResume verifies confirmed vs mismatched empty live inventories.
func TestFixedLiveModelSelectionAcrossSendAndResume(t *testing.T) {
	t.Parallel()

	// Arrange live capabilities for a fixed-model session without selectable Models or ManagedSelector.
	ctrl := gomock.NewController(t)
	confirmedChoice := chat.Selection{
		Model:    "fixed-model",
		Thinking: "high",
	}
	mismatchedChoice := chat.Selection{
		Model:    "retired-model",
		Thinking: "high",
	}
	fixedCaps := chat.Capabilities{
		Images:          nil,
		SteerImages:     false,
		Revision:        1,
		Effective:       mo.Some(confirmedChoice),
		Models:          nil,
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     false,
		ImageKnown:      true,
	}

	makeActor := func(h AgentHandle) *chatActor {
		repo := NewMockSessionRepository(ctrl)
		repo.EXPECT().ReadRecovery(gomock.Any()).Return(nil, nil).AnyTimes()
		dirs := NewMockProjectDirResolver(ctrl)
		dirs.EXPECT().ResolveWorkingDirectory("/repo").Return("/repo", nil).AnyTimes()
		workflows := NewMockManagedWorkflow(ctrl)
		workflows.EXPECT().ManagedGuidance(gomock.Any(), gomock.Any()).Return("", nil).AnyTimes()
		svc := New(repo, nil, dirs, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "http://127.0.0.1:9999",
			Signals:   nil,
			Bindings:  nil,
			Store:     nil,
			Catalog:   nil,
			Workflows: workflows,
		})
		return &chatActor{
			stop:                   nil,
			refresh:                nil,
			refreshWaiter:          nil,
			cancelWork:             nil,
			stopErr:                nil,
			forceClosing:           false,
			manager:                svc,
			id:                     "task-fixed",
			epoch:                  1,
			proof:                  ManagedProof{},
			events:                 nil,
			deltas:                 chatDeltas{},
			thinking:               thinkingStream{},
			barriers:               nil,
			input:                  nil,
			done:                   nil,
			record:                 ManagedRecord{},
			handle:                 h,
			fault:                  nil,
			jobs:                   nil,
			busy:                   false,
			steering:               steeringJob{},
			openBlocks:             nil,
			backgroundAttempt:      0,
			startupStatusPublished: false,
			openStartedAt:          time.Time{},
			appliedSettings:        0,
			skillDeadline:          nil,
			pendingCaps:            mo.Some(fixedCaps),
		}
	}

	// Act on early Send with a confirmed fixed-model session (no ManagedSelector on handle).
	confirmedHandle := NewMockAgentHandle(ctrl)
	confirmedHandle.EXPECT().Submit(gomock.Any(), gomock.Any(), false).Return(nil).Times(1)
	confirmedActor := makeActor(confirmedHandle)
	var earlyConfirmed ManagedRecord
	earlyConfirmed.CWD = "/repo"
	earlyConfirmed.State.ID = "task-fixed"
	earlyConfirmed.State.Status = chat.Starting
	earlyConfirmed.State.Controls.Desired = mo.Some(confirmedChoice)
	earlyMsg := earlyConfirmed.State.NewMessage("run fixed", nil)
	earlyConfirmed = begin(earlyConfirmed, []chat.Message{earlyMsg}, false)
	earlyConfirmed.State.Status = chat.Starting

	readyConfirmed, err := confirmedActor.readyChat(earlyConfirmed)
	require.NoError(t, err)
	require.Equal(t, chat.Working, readyConfirmed.Record.State.Status)
	require.False(t, readyConfirmed.ReturnedAttempt)
	require.NoError(t, confirmedActor.submit(t.Context(), readyConfirmed.Record, confirmedHandle, confirmedChoice))
	sent, err := inputBarrier(readyConfirmed.Record, mo.Some("native-1"))
	require.NoError(t, err)
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)

	// Act on ready Send and explicit Resume with a confirmed fixed-model session.
	readyHandle := NewMockAgentHandle(ctrl)
	readyHandle.EXPECT().Submit(gomock.Any(), gomock.Any(), false).Return(nil).Times(2)
	readyActor := makeActor(readyHandle)
	var readyRec ManagedRecord
	readyRec.CWD = "/repo"
	readyRec.State.ID = "task-fixed-ready"
	readyRec.State.Status = chat.Ready
	readyRec.State.Controls.Capabilities = fixedCaps
	readyRec.State.Controls.Desired = mo.Some(confirmedChoice)
	require.True(t, readyRec.State.CanSend())
	directMsg := readyRec.State.NewMessage("direct send", nil)
	directTurn := begin(readyRec, []chat.Message{directMsg}, false)
	require.NoError(t, readyActor.submit(t.Context(), directTurn, readyHandle, confirmedChoice))
	_, err = inputBarrier(directTurn, mo.Some("native-2"))
	require.NoError(t, err)

	queuedMsg := readyRec.State.NewMessage("resumed send", nil)
	readyRec.State.Queue = []chat.Message{queuedMsg}
	readyRec.State.Controls.Paused = true
	require.True(t, readyRec.State.CanResume())
	claimed, claimedOK := readyRec.State.Claim(true)
	require.True(t, claimedOK)
	resumedTurn := begin(readyRec, claimed, true)
	require.NoError(t, readyActor.submit(t.Context(), resumedTurn, readyHandle, confirmedChoice))
	_, err = inputBarrier(resumedTurn, mo.Some("native-3"))
	require.NoError(t, err)

	// Act on early Send, ready Send, and Resume with a mismatched fixed-model session.
	mismatchHandle := NewMockAgentHandle(ctrl)
	mismatchActor := makeActor(mismatchHandle)
	var earlyMismatch ManagedRecord
	earlyMismatch.CWD = "/repo"
	earlyMismatch.State.ID = "task-fixed-mismatch"
	earlyMismatch.State.Status = chat.Starting
	earlyMismatch.State.Controls.Desired = mo.Some(mismatchedChoice)
	mismatchMsg := earlyMismatch.State.NewMessage("do not send", nil)
	earlyMismatch = begin(earlyMismatch, []chat.Message{mismatchMsg}, false)
	earlyMismatch.State.Status = chat.Starting

	// Assert early Send is held, Send/Resume stay disabled, submit returns SelectionMismatchError, and barrier rejects.
	readyMismatch, err := mismatchActor.readyChat(earlyMismatch)
	require.NoError(t, err)
	require.Equal(t, chat.Ready, readyMismatch.Record.State.Status)
	require.True(t, readyMismatch.ReturnedAttempt)
	require.True(t, readyMismatch.Record.State.Controls.Paused)
	require.Equal(t, chat.HoldSelection, readyMismatch.Record.State.Controls.Hold.MustGet().Kind)
	require.False(t, readyMismatch.Record.State.CanSend())
	require.False(t, readyMismatch.Record.State.CanResume())

	forcedTurn := begin(readyMismatch.Record, []chat.Message{mismatchMsg}, false)
	submitErr := mismatchActor.submit(t.Context(), forcedTurn, mismatchHandle, mismatchedChoice)
	_, isMismatch := errors.AsType[SelectionMismatchError](submitErr)
	require.True(t, isMismatch)
	_, barrierErr := inputBarrier(forcedTurn, mo.Some("native-4"))
	require.ErrorIs(t, barrierErr, errSelectionChanged)
}

// TestStaleDiscoveryInputsDoNotPollutePublishedCatalog checks Env/ExtraArgs/Settings isolation across refresh paths.
func TestStaleDiscoveryInputsDoNotPollutePublishedCatalog(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		// Arrange published settings and a frozen older chat sharing the same backend binding but different Env.
		ctrl := gomock.NewController(t)
		store := NewMockManagedRepository(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		live := NewMockLivePublisher(ctrl)

		publishedSettings := ManagedSettings{
			Choice: config.ManagedOrchestrator{
				Backend:        "codex",
				Model:          "",
				Thinking:       "",
				Instructions:   "",
				Tools:          mo.None[[]string](),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
			Backend: config.Backend{
				Driver:    driver.CodexAppServer,
				Profile:   "",
				Bin:       "codex",
				ExtraArgs: []string{"--profile", "new"},
				Env:       map[string]string{"ACCOUNT": "new"},
				Settings:  []byte(`{"tier":"new"}`),
			},
			ServerSettings: nil,
			IdleTTLSeconds: 60,
			ManagedAgent:   "",
			LaunchOverride: mo.None[chat.Selection](),
		}
		staleEnvSettings := publishedSettings
		staleEnvSettings.Backend.Env = map[string]string{"ACCOUNT": "old"}
		staleArgsSettings := publishedSettings
		staleArgsSettings.Backend.ExtraArgs = []string{"--profile", "old"}
		staleRawSettings := publishedSettings
		staleRawSettings.Backend.Settings = []byte(`{"tier":"old"}`)

		require.Equal(t, publishedSettings.BackendBinding(), staleEnvSettings.BackendBinding())
		require.Equal(t, publishedSettings.BackendBinding(), staleArgsSettings.BackendBinding())
		require.Equal(t, publishedSettings.BackendBinding(), staleRawSettings.BackendBinding())

		snap := ManagedLaunchCatalog{
			Revision:        "rev-pub",
			Workflows:       nil,
			WorkflowOptions: nil,
			Orchestrators: []OrchestratorLaunchSpec{
				{Configuration: "codex", Settings: publishedSettings},
			},
		}
		catalog.EXPECT().ManagedLaunchCatalog().Return(snap).AnyTimes()

		pubEntered := make(chan struct{})
		pubRelease := make(chan struct{})
		var probeAccounts sync.Map
		var probeCount atomic.Int32
		drv := &stubProbeDriver{
			ManagedDriver: nil,
			supportsProbe: true,
			supportsLive:  true,
			probe: func(ctx context.Context, settings ManagedSettings) (chat.CatalogSnapshot, error) {
				probeCount.Add(1)
				account := settings.Backend.Env["ACCOUNT"]
				probeAccounts.Store(account, true)
				if account == "new" {
					close(pubEntered)
					select {
					case <-pubRelease:
					case <-ctx.Done():
						return chat.CatalogSnapshot{}, ctx.Err()
					}
					return chat.CatalogSnapshot{
						Models:     []chat.Model{{Name: "new-account-model", Thinking: nil, ModelOnly: true}},
						Images:     nil,
						ImageKnown: true,
					}, nil
				}
				return chat.CatalogSnapshot{
					Models:     []chat.Model{{Name: "old-account-model", Thinking: nil, ModelOnly: true}},
					Images:     nil,
					ImageKnown: true,
				}, nil
			},
		}
		svc := newCatalogTestService(t, ctrl, store, catalog, live, map[driver.Kind]ManagedDriver{
			driver.CodexAppServer: drv,
		})
		t.Cleanup(func() { require.NoError(t, svc.Close(t.Context())) })

		// Act by running a published RefreshOrchestrator concurrently with a stale-Env Released chat RefreshChatModels.
		store.EXPECT().SaveOrchestratorCatalog(gomock.Any(), gomock.Cond(func(u OrchestratorCatalogUpdate) bool {
			return u.Configuration == "codex" && len(u.Catalog.Models) == 1 &&
				u.Catalog.Models[0].Name == "new-account-model"
		})).Return(nil).Times(1)
		store.EXPECT().ReadOrchestratorState(gomock.Any(), "codex").Return(chat.OrchestratorState{
			Configuration:  "codex",
			BackendBinding: publishedSettings.BackendBinding(),
			Catalog: chat.CatalogSnapshot{
				Models:     []chat.Model{{Name: "new-account-model", Thinking: nil, ModelOnly: true}},
				Images:     nil,
				ImageKnown: true,
			},
			CatalogUpdatedAtMS: mo.Some(int64(2000)),
			DefaultSelection:   mo.None[chat.Selection](),
			StaticSelection:    chat.Selection{},
		}, true, nil).Times(1)

		var oldRec ManagedRecord
		oldRec.Configuration = "codex"
		oldRec.Settings = staleEnvSettings
		oldRec.State.ID, oldRec.State.Epoch, oldRec.State.Status = "task-old-env", 1, chat.Released

		store.EXPECT().
			ChangeChat(gomock.Any(), "task-old-env", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
			DoAndReturn(func(
				_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
			) (chat.Receipt, bool, error) {
				c, err := decide(oldRec)
				if err == nil && c.Record.State.ID != "" {
					oldRec = c.Record
				}
				return chat.Receipt{}, false, err
			}).Times(2)
		live.EXPECT().ExecutionCommitted("task-old-env").Times(1)

		pubRes := make(chan workbench.LaunchOrchestrator, 1)
		pubErr := make(chan error, 1)
		go func() {
			o, err := svc.RefreshOrchestrator(t.Context(), "codex", "rev-pub")
			if err != nil {
				pubErr <- err
				return
			}
			pubRes <- o
		}()
		<-pubEntered

		oldState, canRefresh, err := svc.RefreshChatModels(t.Context(), "task-old-env")
		require.NoError(t, err)
		require.True(t, canRefresh)
		require.Len(t, oldState.Controls.Capabilities.Models, 1)
		require.Equal(t, "old-account-model", oldState.Controls.Capabilities.Models[0].Name)

		close(pubRelease)
		select {
		case err = <-pubErr:
			require.NoError(t, err)
		case orch := <-pubRes:
			require.Len(t, orch.Catalog.Models, 1)
			require.Equal(t, "new-account-model", orch.Catalog.Models[0].Name)
		}
		require.Equal(t, int32(2), probeCount.Load())

		// Assert passive saves (readyChat, replaceCapabilities) and live refresh skip stale discovery inputs.
		handle := struct {
			AgentHandle
			ManagedSelector
		}{
			AgentHandle:     NewMockAgentHandle(ctrl),
			ManagedSelector: stubSelector{},
		}
		liveCaps := chat.Capabilities{
			Images:      nil,
			SteerImages: false,
			Revision:    2,
			Effective: mo.Some(chat.Selection{
				Model:    "old-live",
				Thinking: "",
			}),
			Models:          []chat.Model{{Name: "old-live", Thinking: nil, ModelOnly: true}},
			Commands:        nil,
			CommandsPending: false,
			Steer:           false,
			Compact:         false,
			Provisional:     false,
			ImageKnown:      true,
		}
		actor := &chatActor{
			stop:                   nil,
			refresh:                nil,
			refreshWaiter:          nil,
			cancelWork:             nil,
			stopErr:                nil,
			forceClosing:           false,
			manager:                svc,
			id:                     "task-stale-live",
			epoch:                  1,
			proof:                  ManagedProof{},
			events:                 nil,
			deltas:                 chatDeltas{},
			thinking:               thinkingStream{},
			barriers:               nil,
			input:                  nil,
			done:                   nil,
			record:                 ManagedRecord{},
			handle:                 handle,
			fault:                  nil,
			jobs:                   nil,
			busy:                   false,
			steering:               steeringJob{},
			openBlocks:             nil,
			backgroundAttempt:      0,
			startupStatusPublished: false,
			openStartedAt:          time.Time{},
			appliedSettings:        0,
			skillDeadline:          nil,
			pendingCaps:            mo.Some(liveCaps),
		}
		for _, stale := range []ManagedSettings{staleEnvSettings, staleArgsSettings, staleRawSettings} {
			var startRec ManagedRecord
			startRec.Configuration = "codex"
			startRec.Settings = stale
			startRec.State.ID = "task-stale-live"
			startRec.State.Status = chat.Starting
			readyChange, readyErr := actor.readyChat(startRec)
			require.NoError(t, readyErr)
			require.True(t, readyChange.SaveCatalog.IsNone())

			readyRec := readyChange.Record
			nextCaps := liveCaps
			nextCaps.Revision = 3
			nextCaps.Models = []chat.Model{{Name: "old-live-2", Thinking: nil, ModelOnly: true}}
			replaced, repErr := actor.replaceCapabilities(readyRec, nextCaps)
			require.NoError(t, repErr)
			require.True(t, replaced.SaveCatalog.IsNone())
		}

		// Assert a live RefreshChatModels on a stale-Env actor does not call SaveOrchestratorCatalog.
		var staleReadyRec ManagedRecord
		staleReadyRec.Configuration = "codex"
		staleReadyRec.Settings = staleEnvSettings
		staleReadyRec.State.ID = "task-stale-refresh"
		staleReadyRec.State.Epoch = 4
		staleReadyRec.State.Status = chat.Ready
		staleReadyRec.State.Controls.Capabilities = liveCaps
		actor.id = "task-stale-refresh"
		actor.epoch = 4
		actor.record = staleReadyRec
		actor.input = make(chan struct{}, 1)
		reply := make(chan refreshResult, 1)
		actor.refreshWaiter = reply
		store.EXPECT().ChangeChat(
			gomock.Any(), "task-stale-refresh", mo.None[chat.Intent](), mo.None[string](), gomock.Any(),
		).DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (chat.Receipt, bool, error) {
			c, err := decide(staleReadyRec)
			return chat.Receipt{}, c.Record.State.ID != "", err
		}).Times(1)
		actor.finishRefreshJob(t.Context(), nil)
		res := <-reply
		require.NoError(t, res.err)
	})
}

// TestRefreshOrchestratorReloadDuringProbeReturnsConflict verifies catalog reload during manual refresh returns 409.
func TestRefreshOrchestratorReloadDuringProbeReturnsConflict(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		// Arrange a probe that blocks while the published catalog revision advances from rev-1 to rev-2.
		ctrl := gomock.NewController(t)
		store := NewMockManagedRepository(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		live := NewMockLivePublisher(ctrl)

		spec := OrchestratorLaunchSpec{
			Configuration: "codex",
			Settings: ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        "codex",
					Model:          "",
					Thinking:       "",
					Instructions:   "",
					Tools:          mo.None[[]string](),
					ExcludeTools:   mo.None[[]string](),
					MaxWaitSeconds: mo.None[int](),
				},
				Backend: config.Backend{
					Driver:    driver.CodexAppServer,
					Profile:   "",
					Bin:       "codex",
					ExtraArgs: nil,
					Env:       nil,
					Settings:  nil,
				},
				ServerSettings: nil,
				IdleTTLSeconds: 60,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			},
		}
		var rev atomic.Value
		rev.Store("rev-1")
		catalog.EXPECT().ManagedLaunchCatalog().DoAndReturn(func() ManagedLaunchCatalog {
			return ManagedLaunchCatalog{
				Revision:        rev.Load().(string),
				Workflows:       nil,
				WorkflowOptions: nil,
				Orchestrators:   []OrchestratorLaunchSpec{spec},
			}
		}).AnyTimes()

		entered := make(chan struct{})
		release := make(chan struct{})
		drv := &stubProbeDriver{
			ManagedDriver: nil,
			supportsProbe: true,
			supportsLive:  false,
			probe: func(ctx context.Context, _ ManagedSettings) (chat.CatalogSnapshot, error) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return chat.CatalogSnapshot{}, ctx.Err()
				}
				return chat.CatalogSnapshot{
					Models:     []chat.Model{{Name: "gpt-5.4", Thinking: nil, ModelOnly: true}},
					Images:     nil,
					ImageKnown: true,
				}, nil
			},
		}
		svc := newCatalogTestService(t, ctrl, store, catalog, live, map[driver.Kind]ManagedDriver{
			driver.CodexAppServer: drv,
		})
		t.Cleanup(func() { require.NoError(t, svc.Close(t.Context())) })

		// Act by starting RefreshOrchestrator on rev-1, reloading to rev-2 mid-probe, then releasing the probe.
		errCh := make(chan error, 1)
		go func() {
			_, err := svc.RefreshOrchestrator(t.Context(), "codex", "rev-1")
			errCh <- err
		}()
		<-entered
		rev.Store("rev-2")
		close(release)

		// Assert manual refresh returns workbench.ConflictError without persisting or projecting stale state.
		err := <-errCh
		conflictErr, isConflict := errors.AsType[workbench.ConflictError](err)
		require.True(t, isConflict)
		require.Equal(t, revisionField, conflictErr.Field)
	})
}

// TestRefreshOrchestratorImmediateRetryAfterCancel verifies retrying during canceled teardown starts a fresh probe.
func TestRefreshOrchestratorImmediateRetryAfterCancel(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		// Arrange a probe whose first invocation blocks in teardown after observing cancellation.
		ctrl := gomock.NewController(t)
		store := NewMockManagedRepository(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		live := NewMockLivePublisher(ctrl)

		spec := OrchestratorLaunchSpec{
			Configuration: "codex",
			Settings: ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        "codex",
					Model:          "",
					Thinking:       "",
					Instructions:   "",
					Tools:          mo.None[[]string](),
					ExcludeTools:   mo.None[[]string](),
					MaxWaitSeconds: mo.None[int](),
				},
				Backend: config.Backend{
					Driver:    driver.CodexAppServer,
					Profile:   "",
					Bin:       "codex",
					ExtraArgs: nil,
					Env:       nil,
					Settings:  nil,
				},
				ServerSettings: nil,
				IdleTTLSeconds: 60,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			},
		}
		catalog.EXPECT().ManagedLaunchCatalog().Return(ManagedLaunchCatalog{
			Revision:        "rev-retry",
			Workflows:       nil,
			WorkflowOptions: nil,
			Orchestrators:   []OrchestratorLaunchSpec{spec},
		}).AnyTimes()

		var probeCalls atomic.Int32
		firstEntered := make(chan struct{})
		firstCanceled := make(chan struct{})
		cleanupRelease := make(chan struct{})
		drv := &stubProbeDriver{
			ManagedDriver: nil,
			supportsProbe: true,
			supportsLive:  false,
			probe: func(ctx context.Context, _ ManagedSettings) (chat.CatalogSnapshot, error) {
				if probeCalls.Add(1) == 1 {
					close(firstEntered)
					<-ctx.Done()
					close(firstCanceled)
					<-cleanupRelease
					return chat.CatalogSnapshot{}, ctx.Err()
				}
				return chat.CatalogSnapshot{
					Models:     []chat.Model{{Name: "fresh-model", Thinking: nil, ModelOnly: true}},
					Images:     nil,
					ImageKnown: true,
				}, nil
			},
		}
		svc := newCatalogTestService(t, ctrl, store, catalog, live, map[driver.Kind]ManagedDriver{
			driver.CodexAppServer: drv,
		})

		// Act by canceling the sole caller and immediately retrying while probe 1 is still blocked in teardown.
		ctx1, cancel1 := context.WithCancel(t.Context())
		err1 := make(chan error, 1)
		go func() {
			_, err := svc.RefreshOrchestrator(ctx1, "codex", "rev-retry")
			err1 <- err
		}()
		<-firstEntered
		cancel1()
		require.ErrorIs(t, <-err1, context.Canceled)
		<-firstCanceled

		store.EXPECT().SaveOrchestratorCatalog(gomock.Any(), gomock.Any()).Return(nil).Times(1)
		store.EXPECT().ReadOrchestratorState(gomock.Any(), "codex").Return(chat.OrchestratorState{
			Configuration:  "codex",
			BackendBinding: spec.Settings.BackendBinding(),
			Catalog: chat.CatalogSnapshot{
				Models:     []chat.Model{{Name: "fresh-model", Thinking: nil, ModelOnly: true}},
				Images:     nil,
				ImageKnown: true,
			},
			CatalogUpdatedAtMS: mo.Some(int64(3000)),
			DefaultSelection:   mo.None[chat.Selection](),
			StaticSelection:    chat.Selection{},
		}, true, nil).Times(1)

		orch, err := svc.RefreshOrchestrator(t.Context(), "codex", "rev-retry")

		// Assert the retry started a fresh probe and succeeded, while Close still drains the first probe's teardown.
		require.NoError(t, err)
		require.Equal(t, int32(2), probeCalls.Load())
		require.Len(t, orch.Catalog.Models, 1)
		require.Equal(t, "fresh-model", orch.Catalog.Models[0].Name)

		closeDone := make(chan error, 1)
		go func() { closeDone <- svc.Close(t.Context()) }()
		synctest.Wait()
		select {
		case closeErr := <-closeDone:
			t.Fatalf("Service.Close returned before canceled probe teardown completed: %v", closeErr)
		default:
		}
		close(cleanupRelease)
		require.NoError(t, <-closeDone)
	})
}
