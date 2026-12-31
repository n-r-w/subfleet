//go:build !integration

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// reloadFixture holds the lifecycle ports and threshold for the real daemon use case.
type reloadFixture struct {
	catalog *MockCatalogLifecycle

	session *MockSessionLifecycle
	managed *MockManagedAgentManager
	level   *slog.LevelVar
}

// arrangeReload initializes the published policy before a test exercises the reload path.
func arrangeReload(t *testing.T, initial config.Config, load ConfigLoader) (*Service, reloadFixture) {
	t.Helper()
	ctrl := gomock.NewController(t)
	f := reloadFixture{
		catalog: NewMockCatalogLifecycle(ctrl),

		session: NewMockSessionLifecycle(ctrl),
		managed: NewMockManagedAgentManager(ctrl),
		level:   new(slog.LevelVar),
	}
	gomock.InOrder(
		f.managed.EXPECT().Materialize(gomock.Any(), initial).Return(ManagedDefinitions{}, nil),
		f.session.EXPECT().ReconcileOrchestrators(gomock.Any(), initial).Return(nil),
		f.catalog.EXPECT().Publish(initial),
	)
	d, err := New(t.Context(), initial, load, f.catalog, f.session,
		map[driver.Kind]ManagedAgentManager{driver.TmuxSession: f.managed}, f.level, func() {}, nil, nil, nil, nil)
	require.NoError(t, err)
	return d, f
}

// startupConfig provides fixed settings and an initial threshold distinct from reload candidates.
func startupConfig() config.Config {
	return config.Config{
		Memory: config.MemoryConfig{},
		Port:   0,
		Web: config.WebConfig{
			Host: config.Loopback,
			Port: mo.Some(7338),
		},
		StateDir:             "startup-state",
		WorktreesDir:         "startup-worktrees",
		WorktreeBranchPrefix: "wt/",
		LogMaxSizeMiB:        10,
		LogMaxArchives:       3,
		LogLevel:             "warn",
		MaxDepth:             3,
		IdleTTLSeconds:       100,
		AutoArchiveAfterDays: 30,

		Backends:                  nil,
		Agents:                    nil,
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              config.Permissions{},
	}
}

// TestRejectedReloadKeepsThreshold checks that prepublication failures leave the threshold and memory policy unchanged.
func TestRejectedReloadKeepsThreshold(t *testing.T) {
	t.Parallel()
	// Arrange a validation failure followed by a candidate that cannot be materialized.
	initial := startupConfig()
	candidate := initial
	candidate.LogLevel = "debug"
	candidate.Memory.Enabled = true
	validationFailure := errors.New("invalid candidate cause")
	materializationFailure := errors.New("managed directory cause")
	loadErr := fmt.Errorf("load candidate: %w", validationFailure)
	d, f := arrangeReload(t, initial, func() (config.Config, error) { return candidate, loadErr })
	ctrl := gomock.NewController(t)
	d.memory, d.workspace, d.quota, d.autoArchive = NewMockMemoryConfigSync(ctrl), NewMockWorkspaceChangeNotifier(ctrl),
		NewMockQuotaConfigSync(ctrl), NewMockAutoArchiveConfigSync(ctrl)
	f.managed.EXPECT().Materialize(gomock.Any(), candidate).Return(ManagedDefinitions{}, materializationFailure)

	// Act on both candidates, without reinitializing the service.
	firstWarning, firstErr := d.Reload(t.Context())
	firstLevel := f.level.Level()
	loadErr = nil
	secondWarning, secondErr := d.Reload(t.Context())

	// Assert the original error chain survives and neither failure publishes a new threshold or policy.
	require.ErrorIs(t, firstErr, validationFailure)
	require.NoError(t, firstWarning)
	require.ErrorIs(t, secondErr, materializationFailure)
	require.NoError(t, secondWarning)
	require.Equal(t, slog.LevelWarn, firstLevel)
	require.Equal(t, slog.LevelWarn, f.level.Level())
}

// TestReloadPublishesBeforeSweep checks fixed settings, live configuration and the original cleanup error.
func TestReloadPublishesBeforeSweep(t *testing.T) {
	t.Parallel()
	// Arrange a candidate with changed startup fields and a sweep that fails after publication.
	initial := startupConfig()
	candidate := initial
	candidate.Port, candidate.StateDir = 1, "different-state"
	candidate.Web = config.WebConfig{
		Host: "0.0.0.0",
		Port: mo.Some(9090),
	}
	candidate.LogMaxSizeMiB, candidate.LogMaxArchives = 1, 1
	candidate.LogLevel, candidate.MaxDepth = "info", 1
	candidate.WorktreesDir, candidate.WorktreeBranchPrefix = "different-worktrees", "reload/"
	fixed := initial
	fixed.LogLevel, fixed.MaxDepth = candidate.LogLevel, candidate.MaxDepth
	candidate.Memory.Enabled = true
	fixed.Memory = candidate.Memory
	fixed.WorktreeBranchPrefix = candidate.WorktreeBranchPrefix
	definitions := ManagedDefinitions{
		Agents:        map[string]string{"role": "active definition"},
		Orchestrators: map[string]string{"role": "managed orchestrator definition"},
	}
	prepared := fixed
	prepared.ManagedAgents = definitions.Agents
	prepared.ManagedOrchestratorAgents = definitions.Orchestrators
	pruneErr := errors.New("original cleanup cause")
	refs := []driver.AgentReference{
		{Driver: driver.TmuxSession, Definition: "durable", Launch: ""},
		{Driver: driver.TmuxSession, Definition: "", Launch: "selected"},
	}
	d, f := arrangeReload(t, initial, func() (config.Config, error) { return candidate, nil })
	ctrl := gomock.NewController(t)
	memory := NewMockMemoryConfigSync(ctrl)
	workspace := NewMockWorkspaceChangeNotifier(ctrl)
	d.memory, d.workspace = memory, workspace
	gomock.InOrder(
		f.managed.EXPECT().Materialize(gomock.Any(), fixed).Return(definitions, nil),
		f.session.EXPECT().ReconcileOrchestrators(gomock.Any(), prepared).Return(nil),
		f.catalog.EXPECT().
			Publish(prepared).
			Do(func(config.Config) { require.Equal(t, slog.LevelInfo, f.level.Level()) }),
		memory.EXPECT().ApplyConfig(prepared.Memory).Return(true),
		workspace.EXPECT().NotifyWorkspaceChanged(),
		f.session.EXPECT().SweepManagedAgents(gomock.Any(), driver.TmuxSession, gomock.Any()).DoAndReturn(
			func(ctx context.Context, _ driver.Kind, prune func(context.Context, []driver.AgentReference) error) error {
				return prune(ctx, refs)
			},
		),
		f.managed.EXPECT().Prune(gomock.Any(), prepared, refs).Return(pruneErr),
	)

	// Act by reloading while selected and durable definitions must survive the sweep.
	warning, err := d.Reload(t.Context())

	// Assert cleanup failure neither rejects the candidate nor rolls back publication.
	require.NoError(t, err)
	require.ErrorIs(t, warning, pruneErr)
	require.Equal(t, slog.LevelInfo, f.level.Level())
}

// TestReloadSerializesThroughCleanup checks that pruning stays inside reload serialization.
func TestReloadSerializesThroughCleanup(t *testing.T) {
	t.Parallel()
	// Arrange a reload held during pruning and a loader that signals each time it is invoked.
	initial := startupConfig()
	loaded := make(chan struct{}, 2)
	pruning, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	d, f := arrangeReload(t, initial, func() (config.Config, error) {
		loaded <- struct{}{}
		return initial, nil
	})
	f.managed.EXPECT().Materialize(gomock.Any(), initial).Return(ManagedDefinitions{}, nil).Times(2)
	f.session.EXPECT().ReconcileOrchestrators(gomock.Any(), initial).Return(nil).Times(2)
	f.catalog.EXPECT().Publish(initial).Times(2)
	gomock.InOrder(
		f.session.EXPECT().SweepManagedAgents(gomock.Any(), driver.TmuxSession, gomock.Any()).DoAndReturn(
			func(context.Context, driver.Kind, func(context.Context, []driver.AgentReference) error) error {
				close(pruning)
				<-release
				return nil
			},
		),
		f.session.EXPECT().SweepManagedAgents(gomock.Any(), driver.TmuxSession, gomock.Any()).Return(nil),
	)
	replies := make(chan error, 2)
	reload := func() {
		warning, err := d.Reload(t.Context())
		replies <- errors.Join(warning, err)
	}

	// Act by starting a reload and waiting for it to enter pruning.
	go reload()
	<-pruning
	<-loaded

	// Assert serialization still covers pruning, then complete both requests.
	// A blocked mutex acquisition cannot be observed with synctest.Wait.
	unlocked := d.serial.TryLock()
	if unlocked {
		d.serial.Unlock()
	}
	go reload()
	unblock()
	first, second := <-replies, <-replies
	require.False(t, unlocked, "reload released serialization before cleanup finished")
	require.Len(t, loaded, 1)
	require.NoError(t, first)
	require.NoError(t, second)
}

// TestReloadDrainsAfterAdmissionCloses checks the shutdown handoff with an admitted loader held at a signal.
func TestReloadDrainsAfterAdmissionCloses(t *testing.T) {
	t.Parallel()
	// Use a real deadline: if admission regresses, waiting for the reload mutex does not advance bubble time.
	deadline, expire := context.WithTimeout(t.Context(), 3*time.Second)
	defer expire()
	timedOut := deadline.Done()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a held load and independent cancellation for the admitted requester.
		initial := startupConfig()
		entered, unblock := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(unblock) })
		var loading atomic.Bool
		d, f := arrangeReload(t, initial, func() (config.Config, error) {
			if loading.Swap(true) {
				return config.Config{}, errors.New("late reload reached the loader")
			}
			close(entered)
			<-unblock
			return initial, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		swept := make(chan struct{})
		gomock.InOrder(
			f.session.EXPECT().BeginShutdown(),
			f.managed.EXPECT().Materialize(gomock.Any(), initial).DoAndReturn(
				func(reloadCtx context.Context, _ config.Config) (ManagedDefinitions, error) {
					return ManagedDefinitions{}, reloadCtx.Err()
				},
			),
			f.session.EXPECT().ReconcileOrchestrators(gomock.Any(), initial).Return(nil),
			f.catalog.EXPECT().Publish(initial),
			f.session.EXPECT().SweepManagedAgents(gomock.Any(), driver.TmuxSession, gomock.Any()).Do(
				func(context.Context, driver.Kind, func(context.Context, []driver.AgentReference) error) { close(swept) },
			).
				Return(nil),
		)
		f.session.EXPECT().Close(gomock.Any()).DoAndReturn(func(context.Context) error {
			select {
			case <-swept:
				return nil
			default:
				return errors.New("session drain began before the admitted reload swept")
			}
		})
		type result struct{ warning, err error }
		reply, drained := make(chan error, 1), make(chan error, 1)
		late := make(chan result, 1)
		defer release()

		// Act by shutting down and canceling the original requester with its reload still held.
		go func() {
			warning, err := d.Reload(ctx)
			reply <- errors.Join(warning, err)
		}()
		select {
		case <-entered:
		case <-timedOut:
			t.Fatal("first reload did not enter the loader")
		}
		d.BeginShutdown()
		cancel()
		go func() { drained <- d.Close(t.Context()) }()
		synctest.Wait()

		// Assert drain is already waiting before dispatching the late request.
		require.Empty(t, drained, "shutdown drained before releasing the admitted reload")
		go func() {
			warning, err := d.Reload(t.Context())
			late <- result{
				warning: warning,
				err:     err,
			}
		}()
		select {
		case denied := <-late:
			require.NoError(t, denied.warning)
			require.ErrorIs(t, denied.err, config.ErrReloadClosed)
		case <-timedOut:
			t.Fatal("late reload did not return while the admitted reload was held")
		}
		release()
		for _, done := range []<-chan error{reply, drained} {
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-timedOut:
				t.Fatal("admitted reload and shutdown did not finish after release")
			}
		}
	})
}

// TestZeroManagedManagersReloadsWithoutDefinitionsOrSweep checks reload with no registered managers.
func TestZeroManagedManagersReloadsWithoutDefinitionsOrSweep(t *testing.T) {
	t.Parallel()
	// Arrange a daemon service with no registered managed-agent managers.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogLifecycle(ctrl)

	session := NewMockSessionLifecycle(ctrl)
	level := new(slog.LevelVar)
	initial := startupConfig()
	candidate := initial
	candidate.MaxDepth = 5
	memory := NewMockMemoryConfigSync(ctrl)
	workspace := NewMockWorkspaceChangeNotifier(ctrl)
	gomock.InOrder(
		session.EXPECT().ReconcileOrchestrators(gomock.Any(), initial).Return(nil),
		catalog.EXPECT().Publish(initial),
		memory.EXPECT().ApplyConfig(initial.Memory).Return(false),
		session.EXPECT().ReconcileOrchestrators(gomock.Any(), candidate).Return(nil),
		catalog.EXPECT().Publish(candidate),
		memory.EXPECT().ApplyConfig(candidate.Memory).Return(false),
	)
	d, err := New(t.Context(), initial, func() (config.Config, error) { return candidate, nil },
		catalog, session, nil, level, func() {}, memory, workspace, nil, nil)
	require.NoError(t, err)

	// Act by reloading with no registered managers.
	warning, reloadErr := d.Reload(t.Context())

	// Assert reload succeeds without a sweep or workspace notification for unchanged memory settings.
	require.NoError(t, reloadErr)
	require.NoError(t, warning)
}

// TestMultipleManagedManagersMaterializeAndSweepInSortedOrder checks sorted order, merging, and combined warnings.
func TestMultipleManagedManagersMaterializeAndSweepInSortedOrder(t *testing.T) {
	t.Parallel()
	// Arrange two managers registered under distinct driver kinds, both returning definitions and prune warnings.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogLifecycle(ctrl)

	session := NewMockSessionLifecycle(ctrl)
	first := NewMockManagedAgentManager(ctrl)
	second := NewMockManagedAgentManager(ctrl)
	level := new(slog.LevelVar)
	initial := startupConfig()
	candidate := initial
	candidate.MaxDepth = 7

	firstDefs := ManagedDefinitions{
		Agents:        map[string]string{"alpha": "first definition"},
		Orchestrators: map[string]string{"orch-a": "first orch definition"},
	}
	secondDefs := ManagedDefinitions{
		Agents:        map[string]string{"beta": "second definition"},
		Orchestrators: map[string]string{"orch-b": "second orch definition"},
	}
	mergedAgents := map[string]string{"alpha": "first definition", "beta": "second definition"}
	mergedOrchs := map[string]string{"orch-a": "first orch definition", "orch-b": "second orch definition"}
	publishedCandidate := candidate
	publishedCandidate.ManagedAgents = mergedAgents
	publishedCandidate.ManagedOrchestratorAgents = mergedOrchs

	firstRefs := []driver.AgentReference{{Driver: driver.PiRPC, Definition: "durable-pi", Launch: ""}}
	secondRefs := []driver.AgentReference{{Driver: driver.TmuxSession, Definition: "durable-tmux", Launch: ""}}
	firstErr := errors.New("pi prune failed")
	secondErr := errors.New("tmux prune failed")

	gomock.InOrder(
		first.EXPECT().Materialize(gomock.Any(), initial).Return(ManagedDefinitions{}, nil),
		second.EXPECT().Materialize(gomock.Any(), initial).Return(ManagedDefinitions{
			Agents:        map[string]string{},
			Orchestrators: map[string]string{},
		}, nil),
		session.EXPECT().ReconcileOrchestrators(gomock.Any(), initial).Return(nil),
		catalog.EXPECT().Publish(initial),
		first.EXPECT().Materialize(gomock.Any(), candidate).Return(firstDefs, nil),
		second.EXPECT().Materialize(gomock.Any(), candidate).Return(secondDefs, nil),
		session.EXPECT().ReconcileOrchestrators(gomock.Any(), publishedCandidate).Return(nil),
		catalog.EXPECT().Publish(publishedCandidate),
		session.EXPECT().SweepManagedAgents(gomock.Any(), driver.PiRPC, gomock.Any()).DoAndReturn(
			func(ctx context.Context, _ driver.Kind, prune func(context.Context, []driver.AgentReference) error) error {
				return prune(ctx, firstRefs)
			},
		),
		first.EXPECT().Prune(gomock.Any(), publishedCandidate, firstRefs).Return(firstErr),
		session.EXPECT().SweepManagedAgents(gomock.Any(), driver.TmuxSession, gomock.Any()).DoAndReturn(
			func(ctx context.Context, _ driver.Kind, prune func(context.Context, []driver.AgentReference) error) error {
				return prune(ctx, secondRefs)
			},
		),
		second.EXPECT().Prune(gomock.Any(), publishedCandidate, secondRefs).Return(secondErr),
	)

	d, err := New(t.Context(), initial, func() (config.Config, error) { return candidate, nil },
		catalog, session, map[driver.Kind]ManagedAgentManager{
			driver.TmuxSession: second,
			driver.PiRPC:       first,
		}, level, func() {}, nil, nil, nil, nil)
	require.NoError(t, err)

	// Act by reloading so both managers materialize, publish merged definitions, and sweep in sorted kind order.
	warning, reloadErr := d.Reload(t.Context())

	// Assert reload succeeds and combines both cleanup warnings.
	require.NoError(t, reloadErr)
	require.ErrorIs(t, warning, firstErr)
	require.ErrorIs(t, warning, secondErr)
}

// TestReloadAppliesQuotaAndAutoArchiveConfig checks startup/reload auto-archive sync and reload-only quota sync.
func TestReloadAppliesQuotaAndAutoArchiveConfig(t *testing.T) {
	t.Parallel()
	// Arrange a daemon with quota and auto-archive syncs enabled and memory sync disabled.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogLifecycle(ctrl)
	session := NewMockSessionLifecycle(ctrl)
	quotaSync := NewMockQuotaConfigSync(ctrl)
	autoArchiveSync := NewMockAutoArchiveConfigSync(ctrl)
	level := new(slog.LevelVar)
	initial := startupConfig()
	candidate := initial
	candidate.Port = 9999
	candidate.MaxDepth = 9
	candidate.AutoArchiveAfterDays = 7
	published := candidate
	published.Port = initial.Port
	initialReconcile := session.EXPECT().ReconcileOrchestrators(gomock.Any(), initial).Return(nil)
	initialPublish := catalog.EXPECT().Publish(initial).After(initialReconcile)
	initialAutoArchive := autoArchiveSync.EXPECT().
		ApplyAutoArchiveConfig(initial.AutoArchiveAfterDays).
		After(initialPublish)
	reloadReconcile := session.EXPECT().
		ReconcileOrchestrators(gomock.Any(), published).
		Return(nil).
		After(initialAutoArchive)
	reloadPublish := catalog.EXPECT().Publish(published).After(reloadReconcile)
	quotaSync.EXPECT().ApplyConfig(published).After(reloadPublish)
	autoArchiveSync.EXPECT().ApplyAutoArchiveConfig(7).After(reloadPublish)
	d, err := New(
		t.Context(),
		initial,
		func() (config.Config, error) { return candidate, nil },
		catalog,
		session,
		nil,
		level,
		func() {},
		nil,
		nil,
		quotaSync,
		autoArchiveSync,
	)
	require.NoError(t, err)

	// Act by reloading the candidate configuration.
	warning, reloadErr := d.Reload(t.Context())

	// Assert startup applied initial auto-archive days only, and reload delivered both published updates.
	require.NoError(t, reloadErr)
	require.NoError(t, warning)
}

// TestReloadFailsBeforePublishWhenOrchestratorReconcileFails checks reconciliation errors abort before publication.
func TestReloadFailsBeforePublishWhenOrchestratorReconcileFails(t *testing.T) {
	t.Parallel()

	// Arrange an initial daemon and a reload whose orchestrator reconciliation fails.
	initial := startupConfig()
	candidate := initial
	candidate.LogLevel = "debug"
	reconcileErr := errors.New("sqlite writer locked")
	d, f := arrangeReload(t, initial, func() (config.Config, error) { return candidate, nil })
	gomock.InOrder(
		f.managed.EXPECT().Materialize(gomock.Any(), candidate).Return(ManagedDefinitions{}, nil),
		f.session.EXPECT().ReconcileOrchestrators(gomock.Any(), candidate).Return(reconcileErr),
	)

	// Act by attempting to reload.
	warning, err := d.Reload(t.Context())

	// Assert the error is propagated and neither log level nor catalog publication changed.
	require.ErrorIs(t, err, reconcileErr)
	require.NoError(t, warning)
	require.Equal(t, slog.LevelWarn, f.level.Level())
}
