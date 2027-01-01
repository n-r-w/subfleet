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
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// stubSelector provides a stateless ManagedSelector implementation for unit tests.
type stubSelector struct{}

// SelectSettings accepts any selection without external I/O.
func (stubSelector) SelectSettings(context.Context, chat.Selection) error { return nil }

// stubProbeDriver implements ManagedDriver, CatalogProber, and optionally LiveRefreshDriver for catalog tests.
type stubProbeDriver struct {
	ManagedDriver
	supportsProbe bool
	supportsLive  bool
	probe         func(context.Context, ManagedSettings) (chat.CatalogSnapshot, error)
}

// SupportsCatalogProbe reports the stub's configured stateless probe capability.
func (d *stubProbeDriver) SupportsCatalogProbe(ManagedSettings) bool { return d.supportsProbe }

// ProbeModelCatalog delegates to the stub callback.
func (d *stubProbeDriver) ProbeModelCatalog(
	ctx context.Context,
	settings ManagedSettings,
) (chat.CatalogSnapshot, error) {
	return d.probe(ctx, settings)
}

// SupportsLiveRefresh reports the stub's configured live-handle refresh capability.
func (d *stubProbeDriver) SupportsLiveRefresh(config.Backend) bool { return d.supportsLive }

// stubLiveHandle implements AgentHandle and ManagedRefresher for Ready actor refresh tests.
type stubLiveHandle struct {
	AgentHandle
	supportsRefresh bool
	refresh         func(context.Context) error
	closed          atomic.Bool
}

// SupportsLiveRefresh reports whether the live handle supports capability rediscovery.
func (h *stubLiveHandle) SupportsLiveRefresh() bool { return h.supportsRefresh }

// RefreshCapabilities delegates to the stub callback.
func (h *stubLiveHandle) RefreshCapabilities(ctx context.Context) error { return h.refresh(ctx) }

// Close marks the handle closed without external I/O.
func (h *stubLiveHandle) Close() error {
	h.closed.Store(true)
	return nil
}

// newCatalogTestService constructs a Service wired with mock managed ports and custom drivers.
func newCatalogTestService(
	t *testing.T,
	ctrl *gomock.Controller,
	store *MockManagedRepository,
	catalog *MockManagedCatalog,
	live *MockLivePublisher,
	drivers map[driver.Kind]ManagedDriver,
) *Service {
	t.Helper()
	repo := NewMockSessionRepository(ctrl)
	svc := New(repo, nil, nil, nil, nil, live, nil)
	svc.ConfigureManaged(ManagedServices{
		Stops:     nil,
		DaemonURL: "http://127.0.0.1:9999",
		Signals:   nil,
		Bindings:  nil,
		Store:     store,
		Catalog:   catalog,
		Workflows: nil,
	})
	for kind, drv := range drivers {
		svc.RegisterManaged(kind, drv)
	}
	return svc
}

// TestOpenChatSeedingAndSettingsDefaultUpdate checks openChat provisional seeding and guarded SaveDefault writes.
func TestOpenChatSeedingAndSettingsDefaultUpdate(t *testing.T) {
	t.Parallel()

	// Arrange a released chat with a cached catalog and matching active publication.
	ctrl := gomock.NewController(t)
	bindings := NewMockBindingIssuer(ctrl)
	bindings.EXPECT().IssueBinding().Return(ManagedProof{
		Proof:                "p1",
		Verifier:             "v1",
		Ready:                nil,
		ListedTools:          nil,
		RetryProof:           nil,
		SetAutomaticDelivery: nil,
		SetWaitLimit:         nil,
		Retire:               func() {},
	})
	catalog := NewMockManagedCatalog(ctrl)
	settings := ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          "gpt-5.4",
			Thinking:       "high",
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
		IdleTTLSeconds: 60,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}
	catalog.EXPECT().ManagedLaunchCatalog().Return(ManagedLaunchCatalog{
		Revision:        "rev-1",
		Workflows:       nil,
		WorkflowOptions: nil,
		Orchestrators: []OrchestratorLaunchSpec{
			{Configuration: "codex", Settings: settings},
		},
	})
	m := &managedRuntime{
		services: ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: nil,
		},
		drivers:      nil,
		catalog:      newOrchestratorCatalog(),
		mu:           sync.Mutex{},
		handles:      nil,
		closeFailure: nil,
		pending:      nil,
	}
	priorImages := map[string]chat.ImageLimits{
		"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
	}
	var rec ManagedRecord
	rec.Configuration = "codex"
	rec.Settings = settings
	rec.State.ID = "task-1"
	rec.State.Status = chat.Failed
	rec.State.LaunchFailed = true
	rec.State.Controls.Desired = mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	})
	rec.State.Controls.SettingsRevision = 2
	rec.State.Controls.Capabilities = chat.Capabilities{
		Images:      priorImages,
		SteerImages: true,
		Revision:    4,
		Effective: mo.Some(chat.Selection{
			Model:    "old",
			Thinking: "low",
		}),
		Models: []chat.Model{
			{Name: "gpt-5.4", Thinking: []string{"high", "medium"}, ModelOnly: false},
		},
		Commands:        []chat.Command{{Name: "/help", Source: "native", Kind: chat.Standalone, Description: "help"}},
		CommandsPending: true,
		Steer:           true,
		Compact:         true,
		Provisional:     false,
		ImageKnown:      true,
	}

	// Act by reopening the chat and editing settings during Starting.
	opened, _ := m.openChat(change(rec))
	var req chat.Request
	req.Epoch = opened.Record.State.Epoch
	req.CapabilityRevision = opened.Record.State.Controls.Capabilities.Revision
	req.Revision = opened.Record.State.Controls.SettingsRevision
	req.Choice = chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "medium",
	}
	edited, err := m.admitControl(opened.Record, chat.Intent{
		ID:     "op-settings",
		Kind:   chat.Settings,
		Target: "task-1",
		Digest: "d",
	}, req, nil)

	// Assert openChat cleared live-only fields and LaunchFailed while preserving prior inventory as provisional fallback,
	// and Settings populated SaveDefault atomically.
	require.NoError(t, err)
	require.Equal(t, chat.Starting, opened.Record.State.Status)
	require.False(t, opened.Record.State.LaunchFailed)
	caps := opened.Record.State.Controls.Capabilities
	require.True(t, caps.Provisional)
	require.True(t, caps.ImageKnown)
	require.Zero(t, caps.Revision)
	require.True(t, caps.Effective.IsNone())
	require.Empty(t, caps.Commands)
	require.False(t, caps.Steer)
	require.False(t, caps.SteerImages)
	require.False(t, caps.Compact)
	require.Len(t, caps.Models, 1)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}), opened.Record.State.Controls.Desired)
	require.True(t, edited.SaveDefault.IsSome())
	def := edited.SaveDefault.MustGet()
	require.Equal(t, "codex", def.Configuration)
	require.Equal(t, settings.BackendBinding(), def.BackendBinding)
	require.Equal(t, chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}, def.StaticSelection)
	require.Equal(t, chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "medium",
	}, def.Selection)
}

// TestReadyChatHoldsStaleSelectionAndStricterImages verifies pre-write holdUnsentAttempt in readyChat.
func TestReadyChatHoldsStaleSelectionAndStricterImages(t *testing.T) {
	t.Parallel()

	// Arrange a Starting chat with a Preparing attempt targeting a retired cached model.
	ctrl := gomock.NewController(t)
	catalog := NewMockManagedCatalog(ctrl)
	catalog.EXPECT().ManagedLaunchCatalog().Return(ManagedLaunchCatalog{
		Revision:        "rev-hold",
		Workflows:       nil,
		WorkflowOptions: nil,
		Orchestrators:   []OrchestratorLaunchSpec{{Configuration: "codex", Settings: ManagedSettings{}}},
	}).AnyTimes()
	svc := newCatalogTestService(t, ctrl, nil, catalog, nil, nil)
	handle := struct {
		AgentHandle
		ManagedSelector
	}{
		AgentHandle:     NewMockAgentHandle(ctrl),
		ManagedSelector: stubSelector{},
	}
	actor := &chatActor{
		stop:                   nil,
		refresh:                nil,
		refreshWaiter:          nil,
		cancelWork:             nil,
		stopErr:                nil,
		forceClosing:           false,
		manager:                svc,
		id:                     "task-hold",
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
		pendingCaps: mo.Some(chat.Capabilities{
			Images: map[string]chat.ImageLimits{
				"live-model": {Supported: false, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
			},
			SteerImages: false,
			Revision:    1,
			Effective: mo.Some(chat.Selection{
				Model:    "live-model",
				Thinking: "high",
			}),
			Models:          []chat.Model{{Name: "live-model", Thinking: []string{"high"}, ModelOnly: false}},
			Commands:        nil,
			CommandsPending: false,
			Steer:           false,
			Compact:         false,
			Provisional:     false,
			ImageKnown:      true,
		}),
	}
	var rec ManagedRecord
	rec.Configuration = "codex"
	rec.State.ID = "task-hold"
	rec.State.Status = chat.Starting
	rec.State.LaunchFailed = true
	rec.State.Controls.Desired = mo.Some(chat.Selection{
		Model:    "retired-model",
		Thinking: "high",
	})
	msg := rec.State.NewMessage("check status", nil)
	rec = begin(rec, []chat.Message{msg}, false)
	rec.State.Status = chat.Starting

	// Act by transitioning Starting -> Ready with live capabilities lacking retired-model.
	committed, err := actor.readyChat(rec)

	// Assert the unsent prompt is returned to the paused queue with HoldSelection, FinishOpen=Done, and SaveCatalog.
	require.NoError(t, err)
	require.Equal(t, chat.Ready, committed.Record.State.Status)
	require.False(t, committed.Record.State.LaunchFailed)
	require.Equal(t, chat.Done, committed.FinishOpen)
	require.Equal(t, chat.Done, committed.FinishInput)
	require.True(t, committed.ReturnedAttempt)
	require.Empty(t, committed.Event)
	require.True(t, committed.SaveCatalog.IsSome())
	require.True(t, committed.Record.State.Controls.Paused)
	require.Len(t, committed.Record.State.Queue, 1)
	hold := committed.Record.State.Controls.Hold.MustGet()
	require.Equal(t, chat.HoldSelection, hold.Kind)
	require.Equal(t, msg.ID, hold.ItemID)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "retired-model",
		Thinking: "high",
	}), hold.Selection)

	// Arrange a second Starting attempt with an image on the live text-only model.
	var imgRec ManagedRecord
	imgRec.Configuration = "codex"
	imgRec.State.ID = "task-img"
	imgRec.State.Status = chat.Starting
	imgMsg := imgRec.State.NewMessage(
		"inspect image",
		[]chat.Image{{ID: "img-1", MediaType: "image/png", Size: 10, Width: 1, Height: 1}},
	)
	imgRec = begin(imgRec, []chat.Message{imgMsg}, false)
	imgRec.State.Status = chat.Starting

	// Act by transitioning Starting -> Ready where live-model has Supported=false for images.
	imgCommitted, err := actor.readyChat(imgRec)

	// Assert the unsent prompt is held with HoldImageLimit rather than dispatched or failed.
	require.NoError(t, err)
	require.Equal(t, chat.Ready, imgCommitted.Record.State.Status)
	require.True(t, imgCommitted.ReturnedAttempt)
	imgHold := imgCommitted.Record.State.Controls.Hold.MustGet()
	require.Equal(t, chat.HoldImageLimit, imgHold.Kind)
	require.Equal(t, imgMsg.ID, imgHold.ItemID)
}

// TestFailedSubmissionHoldFallbackAndLaunchFailed verifies hold fallback past older queue and LaunchFailed rules.
func TestFailedSubmissionHoldFallbackAndLaunchFailed(t *testing.T) {
	t.Parallel()

	// Arrange a direct Preparing attempt whose message ID is newer than an already-paused queue head.
	var rec ManagedRecord
	rec.State.ID = "task-direct"
	older := rec.State.NewMessage("older queued", nil)
	rec.State.Queue = []chat.Message{older}
	rec.State.Controls.Paused = true
	newer := rec.State.NewMessage("newer direct", nil)
	rec = begin(rec, []chat.Message{newer}, false)
	job := chatJob{
		model:    "retired",
		compact:  "",
		action:   "",
		attempt:  rec.State.Version.AttemptID,
		settings: 0,
		refresh:  false,
		handle:   nil,
		err: SelectionMismatchError{
			Cause:  errors.New("unsupported"),
			Reason: "unsupported model",
		},
	}

	// Act by settling the failed submission when canRestoreToQueue is false.
	fallback, err := job.failedSubmission(rec)

	// Assert the older paused queue stays untouched and fallback retainHandle marks the direct attempt refused.
	require.NoError(t, err)
	require.False(t, fallback.ReturnedAttempt)
	require.Equal(t, chat.Ready, fallback.Record.State.Status)
	require.Equal(t, "unsupported model", fallback.Record.State.Diagnostic)
	require.Len(t, fallback.Record.State.Queue, 1)
	require.Equal(t, older.ID, fallback.Record.State.Queue[0].ID)

	// Act by calling failChat on Starting vs Working states.
	var startingRec ManagedRecord
	startingRec.State.ID = "task-start"
	startingRec.State.Status = chat.Starting
	failedStart := failChat(startingRec, errors.New("boom"))
	var workingRec ManagedRecord
	workingRec.State.ID = "task-work"
	workingRec.State.Status = chat.Working
	failedWork := failChat(workingRec, errors.New("boom"))

	// Assert LaunchFailed is true only when startup failed.
	require.True(t, failedStart.Record.State.LaunchFailed)
	require.False(t, failedWork.Record.State.LaunchFailed)
}

// TestReplaceCapabilitiesSavesOnlyOnInventoryChange verifies Effective-only updates do not trigger SaveCatalog.
func TestReplaceCapabilitiesSavesOnlyOnInventoryChange(t *testing.T) {
	t.Parallel()

	// Arrange a Ready actor with existing live capabilities.
	ctrl := gomock.NewController(t)
	catalog := NewMockManagedCatalog(ctrl)
	catalog.EXPECT().ManagedLaunchCatalog().Return(ManagedLaunchCatalog{
		Revision:        "rev-caps",
		Workflows:       nil,
		WorkflowOptions: nil,
		Orchestrators:   []OrchestratorLaunchSpec{{Configuration: "codex", Settings: ManagedSettings{}}},
	}).AnyTimes()
	svc := newCatalogTestService(t, ctrl, nil, catalog, nil, nil)
	handle := struct {
		AgentHandle
		ManagedSelector
	}{
		AgentHandle:     NewMockAgentHandle(ctrl),
		ManagedSelector: stubSelector{},
	}
	actor := &chatActor{
		stop:                   nil,
		refresh:                nil,
		refreshWaiter:          nil,
		cancelWork:             nil,
		stopErr:                nil,
		forceClosing:           false,
		manager:                svc,
		id:                     "task-caps",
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
		pendingCaps:            mo.None[chat.Capabilities](),
	}
	models := []chat.Model{{Name: "gpt-5.4", Thinking: []string{"medium", "high"}, ModelOnly: false}}
	images := map[string]chat.ImageLimits{
		"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
	}
	var rec ManagedRecord
	rec.Configuration = "codex"
	rec.State.ID = "task-caps"
	rec.State.Status = chat.Ready
	rec.State.Controls.Capabilities = chat.Capabilities{
		Images:      images,
		SteerImages: false,
		Revision:    1,
		Effective: mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		}),
		Models:          models,
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     false,
		ImageKnown:      true,
	}

	// Act with an Effective-only update and then with a new model added.
	effectiveOnly, err := actor.replaceCapabilities(rec, chat.Capabilities{
		Images:      images,
		SteerImages: false,
		Revision:    2,
		Effective: mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "medium",
		}),
		Models:          models,
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     false,
		ImageKnown:      true,
	})
	require.NoError(t, err)
	inventoryChanged, err := actor.replaceCapabilities(rec, chat.Capabilities{
		Images:      images,
		SteerImages: false,
		Revision:    3,
		Effective: mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "medium",
		}),
		Models: append(models, chat.Model{
			Name:      "gpt-5.4-mini",
			Thinking:  []string{"low"},
			ModelOnly: false,
		}),
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     false,
		ImageKnown:      true,
	})
	require.NoError(t, err)

	// Assert SaveCatalog is omitted on Effective-only changes and populated when Models change.
	require.True(t, effectiveOnly.SaveCatalog.IsNone())
	require.True(t, inventoryChanged.SaveCatalog.IsSome())
	require.Len(t, inventoryChanged.SaveCatalog.MustGet().Catalog.Models, 2)
}

// TestLaunchCatalogBackgroundProbesDeduplicateCapAndDrain checks background probing, concurrency cap, and Close drain.
func TestLaunchCatalogBackgroundProbesDeduplicateCapAndDrain(t *testing.T) {
	t.Parallel()

	// Arrange three stale refreshable orchestrators backed by a probe driver that tracks peak concurrency.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	catalog := NewMockManagedCatalog(ctrl)
	live := NewMockLivePublisher(ctrl)

	var active, peak, calls atomic.Int32
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	drv := &stubProbeDriver{
		ManagedDriver: nil,
		supportsProbe: true,
		supportsLive:  false,
		probe: func(ctx context.Context, _ ManagedSettings) (chat.CatalogSnapshot, error) {
			calls.Add(1)
			cur := active.Add(1)
			for {
				prev := peak.Load()
				if cur <= prev || peak.CompareAndSwap(prev, cur) {
					break
				}
			}
			entered <- struct{}{}
			defer active.Add(-1)
			select {
			case <-release:
			case <-ctx.Done():
				return chat.CatalogSnapshot{}, ctx.Err()
			}
			return chat.CatalogSnapshot{
				Models:     []chat.Model{{Name: "probed", Thinking: nil, ModelOnly: true}},
				Images:     nil,
				ImageKnown: true,
			}, nil
		},
	}
	specFor := func(name string) OrchestratorLaunchSpec {
		return OrchestratorLaunchSpec{
			Configuration: name,
			Settings: ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        name,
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
				IdleTTLSeconds: 60,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			},
		}
	}
	snap := ManagedLaunchCatalog{
		Revision:        "rev-bg",
		Workflows:       []string{"coding"},
		WorkflowOptions: []workbench.WorkflowOption{{ID: "coding", Description: "Implement changes"}},
		Orchestrators:   []OrchestratorLaunchSpec{specFor("a"), specFor("b"), specFor("c")},
	}
	catalog.EXPECT().ManagedLaunchCatalog().Return(snap).AnyTimes()
	store.EXPECT().ReadOrchestratorStates(gomock.Any()).Return(nil, nil).Times(2)
	store.EXPECT().SaveOrchestratorCatalog(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	svc := newCatalogTestService(t, ctrl, store, catalog, live, map[driver.Kind]ManagedDriver{
		driver.CodexAppServer: drv,
	})

	// Act by calling LaunchCatalog twice concurrently while probes are blocked.
	got1, err := svc.LaunchCatalog(t.Context())
	require.NoError(t, err)
	got2, err := svc.LaunchCatalog(t.Context())
	require.NoError(t, err)
	<-entered
	<-entered

	// Assert LaunchCatalog returned immediately, deduplicated per (config, revision), capped concurrency at 2,
	// and Close cancels and drains all in-flight background probes.
	require.Equal(t, "rev-bg", got1.Revision)
	require.Equal(t, got1.WorkflowOptions, got2.WorkflowOptions)
	require.Len(t, got1.Orchestrators, 3)
	require.LessOrEqual(t, peak.Load(), int32(backgroundProbeConcurrency))
	closeDone := make(chan error, 1)
	go func() { closeDone <- svc.Close() }()
	select {
	case closeErr := <-closeDone:
		require.NoError(t, closeErr)
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Service.Close did not cancel and drain background probes")
	}
	require.Equal(t, int32(0), active.Load())
	require.LessOrEqual(t, calls.Load(), int32(3))
}

// TestRefreshOrchestratorSingleFlightErrorsAndCancel checks revision guards, coalescing, error codes, and cancels.
func TestRefreshOrchestratorSingleFlightErrorsAndCancel(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		// Arrange a probe driver with controllable blocking and an unsupported orchestrator.
		ctrl := gomock.NewController(t)
		store := NewMockManagedRepository(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		live := NewMockLivePublisher(ctrl)

		var probeCalls atomic.Int32
		started := make(chan struct{}, 2)
		release := make(chan struct{})
		probeErrCh := make(chan error, 2)
		codexDrv := &stubProbeDriver{
			ManagedDriver: nil,
			supportsProbe: true,
			supportsLive:  true,
			probe: func(ctx context.Context, _ ManagedSettings) (chat.CatalogSnapshot, error) {
				probeCalls.Add(1)
				started <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return chat.CatalogSnapshot{}, ctx.Err()
				}
				select {
				case err := <-probeErrCh:
					return chat.CatalogSnapshot{}, err
				default:
				}
				return chat.CatalogSnapshot{
					Models:     []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
					Images:     nil,
					ImageKnown: true,
				}, nil
			},
		}
		genericDrv := &stubProbeDriver{
			ManagedDriver: nil,
			supportsProbe: false,
			supportsLive:  false,
			probe:         nil,
		}
		codexSpec := OrchestratorLaunchSpec{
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
				IdleTTLSeconds: 60,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			},
		}
		genericSpec := OrchestratorLaunchSpec{
			Configuration: "generic",
			Settings: ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        "generic",
					Model:          "",
					Thinking:       "",
					Instructions:   "",
					Tools:          mo.None[[]string](),
					ExcludeTools:   mo.None[[]string](),
					MaxWaitSeconds: mo.None[int](),
				},
				Backend: config.Backend{
					Driver:    driver.ACP,
					Profile:   driver.ProfileKind("generic"),
					Bin:       "gen",
					ExtraArgs: nil,
					Env:       nil,
					Settings:  nil,
				},
				IdleTTLSeconds: 60,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			},
		}
		snap := ManagedLaunchCatalog{
			Revision:        "rev-1",
			Workflows:       nil,
			WorkflowOptions: nil,
			Orchestrators:   []OrchestratorLaunchSpec{codexSpec, genericSpec},
		}
		catalog.EXPECT().ManagedLaunchCatalog().Return(snap).AnyTimes()
		svc := newCatalogTestService(t, ctrl, store, catalog, live, map[driver.Kind]ManagedDriver{
			driver.CodexAppServer: codexDrv,
			driver.ACP:            genericDrv,
		})
		t.Cleanup(func() { require.NoError(t, svc.Close()) })

		// Act on stale revision, unknown config, and unsupported driver.
		_, staleErr := svc.RefreshOrchestrator(t.Context(), "codex", "stale-rev")
		_, missingErr := svc.RefreshOrchestrator(t.Context(), "unknown", "rev-1")
		_, unsupportedErr := svc.RefreshOrchestrator(t.Context(), "generic", "rev-1")

		// Assert 409, 404, and 400 error classifications.
		_, isConflict := errors.AsType[workbench.ConflictError](staleErr)
		require.True(t, isConflict)
		require.ErrorIs(t, missingErr, workbench.ErrUnknownOrchestrator)
		_, isInvalid := errors.AsType[workbench.InvalidError](unsupportedErr)
		require.True(t, isInvalid)

		// Act with two concurrent callers joining one single-flight probe; cancel the first caller while the second waits.
		store.EXPECT().SaveOrchestratorCatalog(gomock.Any(), gomock.Any()).Return(nil)
		store.EXPECT().ReadOrchestratorState(gomock.Any(), "codex").Return(chat.OrchestratorState{
			Configuration:  "codex",
			BackendBinding: codexSpec.Settings.BackendBinding(),
			Catalog: chat.CatalogSnapshot{
				Models:     []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
				Images:     nil,
				ImageKnown: true,
			},
			CatalogUpdatedAtMS: mo.Some(int64(5000)),
			DefaultSelection:   mo.None[chat.Selection](),
			StaticSelection:    chat.Selection{},
		}, true, nil)

		ctx1, cancel1 := context.WithCancel(t.Context())
		res1 := make(chan error, 1)
		res2 := make(chan workbench.LaunchOrchestrator, 1)
		err2 := make(chan error, 1)
		go func() {
			_, e := svc.RefreshOrchestrator(ctx1, "codex", "rev-1")
			res1 <- e
		}()
		<-started
		go func() {
			o, e := svc.RefreshOrchestrator(t.Context(), "codex", "rev-1")
			if e != nil {
				err2 <- e
				return
			}
			res2 <- o
		}()
		// Wait until caller 2 has joined the shared probe without inspecting internal waiter counts.
		synctest.Wait()
		cancel1()
		require.ErrorIs(t, <-res1, context.Canceled)
		close(release)
		select {
		case e := <-err2:
			require.NoError(t, e)
		case orch := <-res2:
			require.Equal(t, "codex", orch.Name)
			require.Len(t, orch.Catalog.Models, 1)
		}
		require.Equal(t, int32(1), probeCalls.Load())

		// Act on an upstream probe failure.
		probeErrCh <- errors.New("upstream gateway timeout")
		_, upErr := svc.RefreshOrchestrator(t.Context(), "codex", "rev-1")

		// Assert probe failure maps to workbench.UpstreamError (HTTP 502).
		_, isUpstream := errors.AsType[workbench.UpstreamError](upErr)
		require.True(t, isUpstream)
	})
}

// TestRefreshChatModelsAcrossLifecycleStates checks Ready live refresh, stateless refresh, and Working conflicts.
func TestRefreshChatModelsAcrossLifecycleStates(t *testing.T) {
	t.Parallel()

	// Arrange a Service with Codex (probe + live refresh) and generic ACP (neither).
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	catalog := NewMockManagedCatalog(ctrl)
	live := NewMockLivePublisher(ctrl)

	codexDrv := &stubProbeDriver{
		ManagedDriver: nil,
		supportsProbe: true,
		supportsLive:  true,
		probe: func(context.Context, ManagedSettings) (chat.CatalogSnapshot, error) {
			return chat.CatalogSnapshot{
				Models:     []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
				Images:     nil,
				ImageKnown: true,
			}, nil
		},
	}
	codexBackend := config.Backend{
		Driver:    driver.CodexAppServer,
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	codexSettings := ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          "",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend:        codexBackend,
		IdleTTLSeconds: 60,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}
	snap := ManagedLaunchCatalog{
		Revision:        "rev-chat",
		Workflows:       nil,
		WorkflowOptions: nil,
		Orchestrators:   []OrchestratorLaunchSpec{{Configuration: "codex", Settings: codexSettings}},
	}
	catalog.EXPECT().ManagedLaunchCatalog().Return(snap).AnyTimes()
	svc := newCatalogTestService(t, ctrl, store, catalog, live, map[driver.Kind]ManagedDriver{
		driver.CodexAppServer: codexDrv,
	})
	t.Cleanup(func() { require.NoError(t, svc.Close()) })

	// Assert CanRefreshChatModels across states and capabilities.
	stateWith := func(status string, stopping, blocked bool) chat.State {
		var s chat.State
		s.Status, s.Stopping, s.Blocked = status, stopping, blocked
		return s
	}
	require.True(t, svc.CanRefreshChatModels(stateWith(chat.Ready, false, false), codexBackend))
	require.True(t, svc.CanRefreshChatModels(stateWith(chat.Working, false, false), codexBackend))
	require.True(t, svc.CanRefreshChatModels(stateWith(chat.Starting, false, false), codexBackend))
	require.True(t, svc.CanRefreshChatModels(stateWith(chat.Released, false, false), codexBackend))
	require.False(t, svc.CanRefreshChatModels(stateWith(chat.Failed, false, false), codexBackend))
	require.False(t, svc.CanRefreshChatModels(stateWith(chat.Ready, true, false), codexBackend))
	require.False(t, svc.CanRefreshChatModels(stateWith(chat.Released, false, true), codexBackend))

	// Act on a Working chat -> 409 Conflict.
	var workingRec ManagedRecord
	workingRec.Configuration = "codex"
	workingRec.Settings = codexSettings
	workingRec.State.ID, workingRec.State.Epoch, workingRec.State.Status = "task-work", 1, chat.Working
	store.EXPECT().ChangeChat(gomock.Any(), "task-work", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(workingRec)
			return decidedResult(workingRec, c, chat.Receipt{}), err
		})
	_, _, workErr := svc.RefreshChatModels(t.Context(), "task-work")
	_, isConflict := errors.AsType[workbench.ConflictError](workErr)
	require.True(t, isConflict)

	// Act on a Released chat with stale live-only fields; stateless probe marks Provisional and clears live fields.
	var releasedRec ManagedRecord
	releasedRec.Configuration = "codex"
	releasedRec.Settings = codexSettings
	releasedRec.State.ID, releasedRec.State.Epoch, releasedRec.State.Status = "task-rel", 2, chat.Released
	releasedRec.State.Controls.Capabilities.Commands = []chat.Command{
		{Name: "/old", Source: "native", Kind: chat.Standalone, Description: ""},
	}
	releasedRec.State.Controls.Capabilities.Steer = true
	releasedRec.State.Controls.Capabilities.SteerImages = true
	releasedRec.State.Controls.Capabilities.Compact = true
	store.EXPECT().ChangeChat(gomock.Any(), "task-rel", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(releasedRec)
			return decidedResult(releasedRec, c, chat.Receipt{}), err
		})
	store.EXPECT().SaveOrchestratorCatalog(gomock.Any(), gomock.Any()).Return(nil)
	store.EXPECT().ReadOrchestratorState(gomock.Any(), "codex").Return(chat.OrchestratorState{
		Configuration:  "codex",
		BackendBinding: codexSettings.BackendBinding(),
		Catalog: chat.CatalogSnapshot{
			Models:     []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
			Images:     nil,
			ImageKnown: true,
		},
		CatalogUpdatedAtMS: mo.Some(int64(9000)),
		DefaultSelection:   mo.None[chat.Selection](),
		StaticSelection:    chat.Selection{},
	}, true, nil)
	store.EXPECT().ChangeChat(gomock.Any(), "task-rel", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(releasedRec)
			require.NoError(t, err)
			require.True(t, c.Record.State.Controls.Capabilities.Provisional)
			require.Empty(t, c.Record.State.Controls.Capabilities.Commands)
			require.False(t, c.Record.State.Controls.Capabilities.Steer)
			require.False(t, c.Record.State.Controls.Capabilities.SteerImages)
			require.False(t, c.Record.State.Controls.Capabilities.Compact)
			return decidedResult(releasedRec, c, chat.Receipt{}), nil
		})
	live.EXPECT().ExecutionCommitted("task-rel")

	relState, canRefresh, err := svc.RefreshChatModels(t.Context(), "task-rel")
	require.NoError(t, err)
	require.True(t, canRefresh)
	require.Equal(t, releasedRec.State.Version.Revision+1, relState.Version.Revision)
	require.True(t, relState.Controls.Capabilities.Provisional)
	require.Len(t, relState.Controls.Capabilities.Models, 1)

	// Act when another handle wins during a stateless probe. No publication is expected.
	stale := releasedRec
	stale.Configuration = ""
	winner := stale
	winner.State.Epoch++
	winner.State.Status = chat.Ready
	store.EXPECT().
		ChangeChat(gomock.Any(), stale.State.ID, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(
			func(
				_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
			) (ChangeResult, error) {
				c, decErr := decide(winner)
				return decidedResult(winner, c, chat.Receipt{}), decErr
			})
	discarded, _, err := svc.refreshStatelessChat(t.Context(), stale)
	// Assert the winner's writer snapshot is returned unchanged.
	require.NoError(t, err)
	require.Equal(t, winner.State, discarded)

	// Act on a Ready live chat via chatActor.refresh; pump stays responsive for CapabilitiesChanged and saves catalog.
	var readyRec ManagedRecord
	readyRec.Configuration = "codex"
	readyRec.Settings = codexSettings
	readyRec.State.ID, readyRec.State.Epoch, readyRec.State.Status = "task-ready", 3, chat.Ready
	readyRec.State.Controls.Capabilities.Revision = 1
	readyRec.State.Controls.Capabilities.Models = []chat.Model{{Name: "old", Thinking: nil, ModelOnly: true}}
	var actor *chatActor
	liveHandle := &stubLiveHandle{
		AgentHandle:     NewMockAgentHandle(ctrl),
		supportsRefresh: true,
		closed:          atomic.Bool{},
		refresh: func(ctx context.Context) error {
			e := NewBarrierEvent(CapabilitiesChanged, 3)
			e.Capabilities = chat.Capabilities{
				Images:      nil,
				SteerImages: false,
				Revision:    2,
				Effective: mo.Some(chat.Selection{
					Model:    "fresh-live",
					Thinking: "",
				}),
				Models:          []chat.Model{{Name: "fresh-live", Thinking: nil, ModelOnly: true}},
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     false,
				ImageKnown:      true,
			}
			return e.Publish(ctx, actor.events)
		},
	}
	liveHandleWithSelector := struct {
		*stubLiveHandle
		ManagedSelector
	}{
		stubLiveHandle:  liveHandle,
		ManagedSelector: stubSelector{},
	}
	var proof ManagedProof
	proof.Retire = func() {}
	actor = &chatActor{
		stop:                   make(chan stopRequest, 1),
		refresh:                make(chan refreshRequest),
		refreshWaiter:          nil,
		cancelWork:             nil,
		stopErr:                nil,
		forceClosing:           false,
		manager:                svc,
		id:                     "task-ready",
		epoch:                  3,
		proof:                  proof,
		events:                 make(chan DriverEvent),
		deltas:                 chatDeltas{},
		thinking:               thinkingStream{},
		barriers:               nil,
		input:                  make(chan struct{}, 1),
		done:                   make(chan struct{}),
		record:                 readyRec,
		handle:                 liveHandleWithSelector,
		fault:                  nil,
		jobs:                   make(chan chatJob, 1),
		busy:                   false,
		steering:               steeringJob{},
		openBlocks:             nil,
		backgroundAttempt:      0,
		startupStatusPublished: false,
		openStartedAt:          time.Time{},
		appliedSettings:        0,
		skillDeadline:          nil,
		pendingCaps:            mo.None[chat.Capabilities](),
	}
	svc.managed.mu.Lock()
	svc.managed.handles["task-ready"] = actor
	svc.managed.mu.Unlock()
	pumpCtx, stopPump := context.WithCancel(t.Context())
	defer stopPump()
	go func() {
		defer close(actor.done)
		actor.pump(pumpCtx, pumpCtx, make(chan struct{}))
	}()

	currentReady := readyRec
	store.EXPECT().ChangeChat(gomock.Any(), "task-ready", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, decErr := decide(currentReady)
			if decErr == nil && c.Record.State.ID != "" {
				currentReady = c.Record
			}
			return decidedResult(currentReady, c, chat.Receipt{}), decErr
		}).AnyTimes()
	store.EXPECT().SaveOrchestratorCatalog(gomock.Any(), gomock.Any()).Return(nil)
	live.EXPECT().ExecutionCommitted("task-ready").AnyTimes()

	refreshed, canRefreshLive, err := svc.RefreshChatModels(t.Context(), "task-ready")
	require.NoError(t, err)
	require.True(t, canRefreshLive)
	require.Len(t, refreshed.Controls.Capabilities.Models, 1)
	require.Equal(t, "fresh-live", refreshed.Controls.Capabilities.Models[0].Name)
	require.EqualValues(t, 2, refreshed.Controls.Capabilities.Revision)

	// Stop the pump cleanly.
	actor.stop <- stopRequest{
		forceClose: false,
		idleReply:  nil,
	}
	<-actor.done
}

// TestCheckReadyIdleSettingsPolicy verifies checkReady skips pre-open saved overrides on cold resume
// while waking idle settings dispatch for edits made during Starting.
func TestCheckReadyIdleSettingsPolicy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		initialSettings int64
		currentSettings int64
		wantWake        bool
	}{
		{
			name:            "pre-open saved override stays pending without eager idle apply",
			initialSettings: 2,
			currentSettings: 2,
			wantWake:        false,
		},
		{
			name:            "starting-state settings edit wakes eager idle apply",
			initialSettings: 1,
			currentSettings: 2,
			wantWake:        true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a Starting chat actor whose live handle opened on fixture while Desired targets next.
			ctrl := gomock.NewController(t)
			store := NewMockManagedRepository(ctrl)
			live := NewMockLivePublisher(ctrl)
			cat := NewMockManagedCatalog(ctrl)
			svc := newCatalogTestService(t, ctrl, store, cat, live, nil)
			t.Cleanup(func() { require.NoError(t, svc.Close()) })

			liveCaps := chat.Capabilities{
				Images:      map[string]chat.ImageLimits{},
				SteerImages: false,
				Revision:    1,
				Effective: mo.Some(chat.Selection{
					Model:    "fixture",
					Thinking: "high",
				}),
				Models: []chat.Model{
					{Name: "fixture", Thinking: []string{"high"}, ModelOnly: false},
					{Name: "next", Thinking: []string{"low"}, ModelOnly: false},
				},
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     false,
				ImageKnown:      true,
			}
			var rec ManagedRecord
			rec.Configuration = "coding"
			rec.NativeID = "native-1"
			rec.Settings.Backend = config.Backend{
				Driver:    driver.CodexAppServer,
				Profile:   "",
				Bin:       "codex",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			}
			rec.State.ID = "task-ready-policy"
			rec.State.Status = chat.Starting
			rec.State.Epoch = 2
			rec.State.Controls.Capabilities.Provisional = true
			rec.State.Controls.SettingsRevision = tc.currentSettings
			rec.State.Controls.UsedRevision = 1
			rec.State.Controls.Desired = mo.Some(chat.Selection{
				Model:    "next",
				Thinking: "low",
			})
			handle := struct {
				AgentHandle
				ManagedSelector
			}{
				AgentHandle:     NewMockAgentHandle(ctrl),
				ManagedSelector: stubSelector{},
			}
			actor := &chatActor{
				stop:                   make(chan stopRequest, 1),
				refresh:                make(chan refreshRequest),
				refreshWaiter:          nil,
				cancelWork:             nil,
				stopErr:                nil,
				forceClosing:           false,
				manager:                svc,
				id:                     rec.State.ID,
				epoch:                  rec.State.Epoch,
				proof:                  ManagedProof{},
				events:                 make(chan DriverEvent),
				deltas:                 chatDeltas{},
				thinking:               thinkingStream{},
				barriers:               nil,
				input:                  make(chan struct{}, 1),
				done:                   make(chan struct{}),
				record:                 rec,
				handle:                 handle,
				fault:                  nil,
				jobs:                   make(chan chatJob, 1),
				busy:                   false,
				steering:               steeringJob{},
				openBlocks:             nil,
				backgroundAttempt:      0,
				startupStatusPublished: false,
				openStartedAt:          time.Time{},
				appliedSettings:        tc.initialSettings,
				skillDeadline:          nil,
				pendingCaps:            mo.Some(liveCaps),
			}
			cat.EXPECT().ManagedLaunchCatalog().Return(ManagedLaunchCatalog{
				Revision:        "rev-1",
				Workflows:       nil,
				WorkflowOptions: nil,
				Orchestrators:   nil,
			}).AnyTimes()
			store.EXPECT().
				ChangeChat(gomock.Any(), rec.State.ID, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
				DoAndReturn(func(
					_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
				) (ChangeResult, error) {
					c, err := decide(rec)
					require.NoError(t, err)
					rec = c.Record
					return decidedResult(rec, c, chat.Receipt{}), nil
				})
			live.EXPECT().ExecutionCommitted(rec.State.ID)

			// Act by completing readiness transition from Starting to Ready.
			require.NoError(t, actor.checkReady(t.Context(), nil))

			// Assert idle settings dispatch wakes only when SettingsRevision advanced during Starting.
			require.Equal(t, tc.wantWake, actor.hasApplicableIdleSettings())
			require.Equal(t, tc.wantWake, len(actor.input) > 0)
		})
	}
}
