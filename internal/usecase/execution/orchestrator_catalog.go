package execution

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Catalog probing freshness, concurrency bounds, and background diagnostic labels.
const (
	catalogFreshnessTTL             = 12 * time.Hour
	catalogProbeTimeout             = 15 * time.Second
	backgroundProbeConcurrency      = 2
	backgroundCatalogProbeFailedLog = "background model catalog probe failed"
	probeStageProbe                 = "probe"
	probeStageSave                  = "save"
)

// probeKey identifies one single-flight catalog probe for an orchestrator and publication revision.
type probeKey struct {
	// configuration is the named managed orchestrator key (or chat-scoped key for reassigned chats).
	configuration string
	// revision pins the catalog publication revision so pre- and post-reload probes never coalesce.
	revision string
}

// probeCall tracks one in-flight stateless catalog probe shared across concurrent waiters.
type probeCall struct {
	// done closes once probing, optional persistence, and map cleanup complete.
	done chan struct{}
	// cancel aborts the underlying probe context when all waiters leave or shutdown begins.
	cancel context.CancelFunc
	// waiters counts active callers (plus one virtual waiter for background probes).
	waiters int
	// catalog stores the cloned probed catalog snapshot on success.
	catalog chat.CatalogSnapshot
	// stampMS records the observation time in Unix milliseconds.
	stampMS int64
	// probeErr holds any driver probe failure (mapped to upstream 502).
	probeErr error
	// saveErr holds any durable storage failure while saving the probed catalog.
	saveErr error
}

// orchestratorCatalog coordinates single-flight stateless catalog probes and background concurrency caps.
type orchestratorCatalog struct {
	mu       sync.Mutex
	inFlight map[probeKey]*probeCall // Active single-flight probes keyed by configuration and revision.
	bgSem    chan struct{}           // Bounded semaphore limiting background stale-while-revalidate probes.
}

// newOrchestratorCatalog initializes the single-flight probe table and background semaphore.
func newOrchestratorCatalog() orchestratorCatalog {
	return orchestratorCatalog{
		mu:       sync.Mutex{},
		inFlight: make(map[probeKey]*probeCall),
		bgSem:    make(chan struct{}, backgroundProbeConcurrency),
	}
}

// sameDiscoveryInputs reports whether two launch settings produce equivalent backend model discovery inputs.
func sameDiscoveryInputs(a, b ManagedSettings) bool {
	return a.BackendBinding() == b.BackendBinding() &&
		maps.Equal(a.Backend.Env, b.Backend.Env) &&
		slices.Equal(a.Backend.ExtraArgs, b.Backend.ExtraArgs) &&
		bytes.Equal(a.Backend.Settings, b.Backend.Settings)
}

// matchesPublishedDiscovery reports whether r matches the active publication's discovery inputs for its configuration.
func (m *managedRuntime) matchesPublishedDiscovery(r ManagedRecord) (string, bool) {
	if r.Configuration == "" || m.services.Catalog == nil {
		return "", false
	}
	snap := m.services.Catalog.ManagedLaunchCatalog()
	spec, found := findOrchestratorSpec(snap.Orchestrators, r.Configuration)
	if !found || !sameDiscoveryInputs(r.Settings, spec.Settings) {
		return "", false
	}
	return snap.Revision, true
}

// catalogUpdateForRecord builds a guarded orchestrator catalog update when caps advertises models
// and r matches the currently published discovery inputs for its configuration.
func (m *managedRuntime) catalogUpdateForRecord(
	r ManagedRecord,
	caps chat.Capabilities,
) mo.Option[OrchestratorCatalogUpdate] {
	if len(caps.Models) == 0 {
		return mo.None[OrchestratorCatalogUpdate]()
	}
	if _, ok := m.matchesPublishedDiscovery(r); !ok {
		return mo.None[OrchestratorCatalogUpdate]()
	}
	return mo.Some(OrchestratorCatalogUpdate{
		Configuration:  r.Configuration,
		BackendBinding: r.BackendBinding(),
		Catalog: chat.CatalogSnapshot{
			Models:     caps.Models,
			Images:     caps.Images,
			ImageKnown: caps.ImageKnown,
		}.Clone(),
		ObservedAtMS: time.Now().UnixMilli(),
	})
}

// rememberedDefaultUpdate builds a guarded default-preference write when r matches the active publication.
func (m *managedRuntime) rememberedDefaultUpdate(
	r ManagedRecord,
	choice chat.Selection,
) mo.Option[OrchestratorDefaultUpdate] {
	if r.Configuration == "" || choice.Model == "" || m.services.Catalog == nil {
		return mo.None[OrchestratorDefaultUpdate]()
	}
	snap := m.services.Catalog.ManagedLaunchCatalog()
	for i := range snap.Orchestrators {
		spec := &snap.Orchestrators[i]
		if spec.Configuration != r.Configuration {
			continue
		}
		if spec.Settings.BackendBinding() != r.BackendBinding() {
			return mo.None[OrchestratorDefaultUpdate]()
		}
		return mo.Some(OrchestratorDefaultUpdate{
			Configuration:  r.Configuration,
			BackendBinding: spec.Settings.BackendBinding(),
			StaticSelection: chat.Selection{
				Model:    spec.Settings.Choice.Model,
				Thinking: spec.Settings.Choice.Thinking,
			},
			Selection: choice,
		})
	}
	return mo.None[OrchestratorDefaultUpdate]()
}

// ReconcileOrchestrators reconciles durable per-orchestrator state against cfg before catalog publication.
func (s *Service) ReconcileOrchestrators(ctx context.Context, cfg config.Config) error {
	if s.managed.services.Store == nil {
		return nil
	}
	names := slices.Sorted(maps.Keys(cfg.ManagedOrchestrators))
	targets := make([]OrchestratorTarget, 0, len(names))
	for _, name := range names {
		choice := cfg.ManagedOrchestrators[name]
		backend := cfg.Backends[choice.Backend]
		targets = append(targets, OrchestratorTarget{
			Configuration: name,
			BackendBinding: chat.BackendBindingKey(
				choice.Backend,
				string(backend.Driver),
				string(backend.Profile),
				backend.Bin,
			),
			StaticSelection: chat.Selection{
				Model:    choice.Model,
				Thinking: choice.Thinking,
			},
		})
	}
	return s.managed.services.Store.ReconcileOrchestrators(ctx, targets)
}

// CanRefreshChatModels reports whether a managed chat's current state and backend support on-demand refresh.
func (s *Service) CanRefreshChatModels(state chat.State, backend config.Backend) bool {
	if state.Stopping || state.Blocked || backend.Driver == "" {
		return false
	}
	switch state.Status {
	case chat.Ready, chat.Working:
		return s.supportsLiveRefresh(backend)
	case chat.Starting, chat.Released:
		return s.supportsCatalogProbe(ManagedSettings{
			Choice:         config.ManagedOrchestrator{},
			Backend:        backend,
			ServerSettings: nil,
			IdleTTLSeconds: 0,
			ManagedAgent:   "",
			LaunchOverride: mo.None[chat.Selection](),
		})
	default:
		return false
	}
}

// supportsCatalogProbe checks whether the driver registered for settings supports stateless model probing.
func (s *Service) supportsCatalogProbe(settings ManagedSettings) bool {
	d := s.managed.drivers[settings.Backend.Driver]
	prober, ok := d.(CatalogProber)
	return ok && prober.SupportsCatalogProbe(settings)
}

// supportsLiveRefresh checks whether the driver registered for backend supports live-handle refresh.
func (s *Service) supportsLiveRefresh(backend config.Backend) bool {
	d := s.managed.drivers[backend.Driver]
	refresher, ok := d.(LiveRefreshDriver)
	return ok && refresher.SupportsLiveRefresh(backend)
}

// LaunchCatalog returns one atomic publication snapshot with persisted per-orchestrator catalogs,
// scheduling non-blocking background probes for stale or missing refreshable orchestrators.
func (s *Service) LaunchCatalog(ctx context.Context) (workbench.LaunchCatalog, error) {
	snap := s.managed.services.Catalog.ManagedLaunchCatalog()
	states, err := s.managed.services.Store.ReadOrchestratorStates(ctx)
	if err != nil {
		return workbench.LaunchCatalog{}, err
	}
	byConfig := make(map[string]chat.OrchestratorState, len(states))
	for i := range states {
		byConfig[states[i].Configuration] = states[i]
	}
	nowMS := time.Now().UnixMilli()
	orchestrators := make([]workbench.LaunchOrchestrator, 0, len(snap.Orchestrators))
	for i := range snap.Orchestrators {
		spec := snap.Orchestrators[i]
		row, hasRow := byConfig[spec.Configuration]
		orch, stale := s.projectLaunchOrchestrator(spec, row, hasRow, nowMS)
		orchestrators = append(orchestrators, orch)
		if orch.CanRefreshModels && stale {
			s.scheduleBackgroundProbe(
				probeKey{
					configuration: spec.Configuration,
					revision:      snap.Revision,
				},
				spec,
			)
		}
	}
	return workbench.LaunchCatalog{
		Revision:        snap.Revision,
		Workflows:       snap.Workflows,
		WorkflowOptions: snap.WorkflowOptions,
		Orchestrators:   orchestrators,
	}, nil
}

// projectLaunchOrchestrator combines a configured spec with its durable row and reports staleness.
func (s *Service) projectLaunchOrchestrator(
	spec OrchestratorLaunchSpec,
	row chat.OrchestratorState,
	hasRow bool,
	nowMS int64,
) (orch workbench.LaunchOrchestrator, stale bool) {
	binding := spec.Settings.BackendBinding()
	staticSel := chat.Selection{
		Model:    spec.Settings.Choice.Model,
		Thinking: spec.Settings.Choice.Thinking,
	}
	configured := chat.SelectionFromStatic(staticSel.Model, staticSel.Thinking)
	canRefresh := s.supportsCatalogProbe(spec.Settings)
	var catalog chat.CatalogSnapshot
	defaultSel := configured
	updatedAt := mo.None[time.Time]()
	stale = true
	if hasRow && row.BackendBinding == binding {
		catalog = row.Catalog.Clone()
		defaultSel = chat.ResolveDefaultSelection(row, binding, staticSel)
		if updatedMS, ok := row.CatalogUpdatedAtMS.Get(); ok {
			updatedAt = mo.Some(time.UnixMilli(updatedMS).UTC())
			stale = len(catalog.Models) == 0 || (nowMS-updatedMS) >= catalogFreshnessTTL.Milliseconds()
		}
	}
	return workbench.LaunchOrchestrator{
		Name:                spec.Configuration,
		Catalog:             catalog,
		DefaultSelection:    defaultSel,
		ConfiguredSelection: configured,
		CanRefreshModels:    canRefresh,
		CatalogUpdatedAt:    updatedAt,
	}, stale
}

// RefreshOrchestrator probes one orchestrator's model catalog against an expected publication revision.
func (s *Service) RefreshOrchestrator(
	ctx context.Context,
	configuration, revision string,
) (workbench.LaunchOrchestrator, error) {
	if strings.TrimSpace(configuration) == "" {
		return workbench.LaunchOrchestrator{}, workbench.InvalidError{
			Cause: errors.New("orchestrator configuration is required"),
			Field: configurationField,
		}
	}
	if strings.TrimSpace(revision) == "" {
		return workbench.LaunchOrchestrator{}, workbench.InvalidError{
			Cause: errors.New("launch catalog revision is required"),
			Field: revisionField,
		}
	}
	snap := s.managed.services.Catalog.ManagedLaunchCatalog()
	if revision != snap.Revision {
		return workbench.LaunchOrchestrator{}, workbench.ConflictError{
			Cause:   errors.New("launch catalog revision changed"),
			Field:   revisionField,
			Current: mo.None[chat.State](),
		}
	}
	spec, found := findOrchestratorSpec(snap.Orchestrators, configuration)
	if !found {
		return workbench.LaunchOrchestrator{}, workbench.ErrUnknownOrchestrator
	}
	if !s.supportsCatalogProbe(spec.Settings) {
		return workbench.LaunchOrchestrator{}, workbench.InvalidError{
			Cause: errors.New("model catalog refresh is not supported for this orchestrator"),
			Field: configurationField,
		}
	}
	key := probeKey{
		configuration: configuration,
		revision:      snap.Revision,
	}
	if _, err := s.runCatalogProbe(ctx, key, spec, true); err != nil {
		return workbench.LaunchOrchestrator{}, err
	}
	if current := s.managed.services.Catalog.ManagedLaunchCatalog(); current.Revision != revision {
		return workbench.LaunchOrchestrator{}, workbench.ConflictError{
			Cause:   errors.New("launch catalog revision changed"),
			Field:   revisionField,
			Current: mo.None[chat.State](),
		}
	}
	row, hasRow, err := s.managed.services.Store.ReadOrchestratorState(ctx, configuration)
	if err != nil {
		return workbench.LaunchOrchestrator{}, err
	}
	orch, _ := s.projectLaunchOrchestrator(spec, row, hasRow, time.Now().UnixMilli())
	return orch, nil
}

// RefreshChatModels refreshes one managed chat's model catalog using live or stateless discovery.
func (s *Service) RefreshChatModels(ctx context.Context, taskID string) (chat.State, bool, error) {
	if err := s.enterChat(); err != nil {
		return chat.State{}, false, err
	}
	defer s.actors.Done()
	record, err := s.readChatSnapshot(ctx, taskID)
	if err != nil {
		return chat.State{}, false, err
	}
	state := record.State
	canRefresh := s.CanRefreshChatModels(state, record.Settings.Backend)
	if state.Stopping || state.Blocked {
		return chat.State{}, false, unavailable(state)
	}
	switch state.Status {
	case chat.Working, chat.Failed:
		return chat.State{}, canRefresh, unavailable(state)
	case chat.Ready:
		return s.refreshReadyChat(ctx, record)
	case chat.Starting, chat.Released:
		return s.refreshStatelessChat(ctx, record)
	default:
		return chat.State{}, false, unavailable(state)
	}
}

// readChatSnapshot reads the current durable ManagedRecord without mutating state.
func (s *Service) readChatSnapshot(ctx context.Context, taskID string) (ManagedRecord, error) {
	var snapshot ManagedRecord
	_, _, err := s.managed.services.Store.ChangeChat(
		ctx,
		taskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r ManagedRecord) (ManagedChange, error) {
			snapshot = r
			return ManagedChange{}, nil
		},
	)
	return snapshot, err
}

// refreshReadyChat dispatches a live capability refresh through the active Ready actor.
func (s *Service) refreshReadyChat(ctx context.Context, record ManagedRecord) (chat.State, bool, error) {
	state := record.State
	canRefresh := s.CanRefreshChatModels(state, record.Settings.Backend)
	if !s.supportsLiveRefresh(record.Settings.Backend) {
		return chat.State{}, false, workbench.InvalidError{
			Cause: errors.New("live model refresh is not supported for this assistant"),
			Field: taskField,
		}
	}
	if !state.ReadyIdle() {
		return chat.State{}, canRefresh, unavailable(state)
	}
	s.managed.mu.Lock()
	actor := s.managed.handles[state.ID]
	s.managed.mu.Unlock()
	if actor == nil || actor.epoch != state.Epoch {
		return chat.State{}, canRefresh, unavailable(state)
	}
	req := refreshRequest{reply: make(chan refreshResult, 1)}
	select {
	case actor.refresh <- req:
	case <-actor.done:
		return chat.State{}, canRefresh, unavailable(state)
	case <-s.shutdown:
		return chat.State{}, false, errClosing
	case <-ctx.Done():
		return chat.State{}, canRefresh, ctx.Err()
	}
	select {
	case res := <-req.reply:
		return res.state, s.CanRefreshChatModels(res.state, record.Settings.Backend), res.err
	case <-actor.done:
		return chat.State{}, canRefresh, unavailable(state)
	case <-s.shutdown:
		return chat.State{}, false, errClosing
	case <-ctx.Done():
		return chat.State{}, canRefresh, ctx.Err()
	}
}

// refreshStatelessChat runs a stateless catalog probe outside locks and applies it to a Starting or Released chat.
func (s *Service) refreshStatelessChat(ctx context.Context, record ManagedRecord) (chat.State, bool, error) {
	if !s.supportsCatalogProbe(record.Settings) {
		return chat.State{}, false, workbench.InvalidError{
			Cause: errors.New("model catalog refresh is not supported for this assistant"),
			Field: taskField,
		}
	}
	key, saveToStore := s.statelessProbeTarget(record)
	spec := OrchestratorLaunchSpec{
		Configuration: record.Configuration,
		Settings:      record.Settings,
	}
	probed, err := s.runCatalogProbe(ctx, key, spec, saveToStore)
	if err != nil {
		return chat.State{}, s.CanRefreshChatModels(record.State, record.Settings.Backend), err
	}
	merged, err := s.resolveMergedCatalog(ctx, record, probed, key.revision, saveToStore)
	if err != nil {
		return chat.State{}, s.CanRefreshChatModels(record.State, record.Settings.Backend), err
	}
	updated, committed, err := s.commitStatelessCatalog(ctx, record, merged)
	if err != nil {
		return chat.State{}, s.CanRefreshChatModels(record.State, record.Settings.Backend), err
	}
	if committed {
		s.live.ExecutionCommitted(record.State.ID)
	}
	return updated, s.CanRefreshChatModels(updated, record.Settings.Backend), nil
}

// resolveMergedCatalog reloads the stored catalog after a matching probe so preserved image metadata carries over.
func (s *Service) resolveMergedCatalog(
	ctx context.Context,
	record ManagedRecord,
	probed chat.CatalogSnapshot,
	revision string,
	saveToStore bool,
) (chat.CatalogSnapshot, error) {
	if !saveToStore || record.Configuration == "" {
		return probed, nil
	}
	currentRevision, ok := s.managed.matchesPublishedDiscovery(record)
	if !ok || currentRevision != revision {
		return probed, nil
	}
	stored, found, err := s.managed.services.Store.ReadOrchestratorState(ctx, record.Configuration)
	if err != nil {
		return chat.CatalogSnapshot{}, err
	}
	if found && stored.BackendBinding == record.BackendBinding() && len(stored.Catalog.Models) > 0 {
		return stored.Catalog.Clone(), nil
	}
	return probed, nil
}

// commitStatelessCatalog applies a probed provisional catalog if the chat's epoch and status did not advance.
func (s *Service) commitStatelessCatalog(
	ctx context.Context,
	record ManagedRecord,
	merged chat.CatalogSnapshot,
) (updated chat.State, committed bool, err error) {
	_, _, err = s.managed.services.Store.ChangeChat(
		ctx,
		record.State.ID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(cur ManagedRecord) (ManagedChange, error) {
			updated = cur.State
			// Discard if a live Ready transition or another epoch won while probing.
			if cur.State.Epoch != record.State.Epoch || cur.State.Status != record.State.Status ||
				cur.State.Stopping || cur.State.Blocked || len(merged.Models) == 0 {
				return ManagedChange{}, nil
			}
			c := change(cur)
			caps := cur.State.Controls.Capabilities
			cloned := merged.Clone()
			caps.Models = cloned.Models
			caps.Images = cloned.Images
			caps.ImageKnown = cloned.ImageKnown
			caps.Provisional = true
			if cur.State.Status == chat.Released {
				caps.Commands = nil
				caps.CommandsPending = false
				caps.Steer = false
				caps.SteerImages = false
				caps.Compact = false
			}
			c.Record.State.ApplyCapabilities(caps)
			updated = c.Record.State
			committed = true
			return c, nil
		},
	)
	return updated, committed, err
}

// statelessProbeTarget chooses a publication-bound key only when the chat matches the active discovery inputs.
func (s *Service) statelessProbeTarget(record ManagedRecord) (key probeKey, saveToStore bool) {
	if revision, ok := s.managed.matchesPublishedDiscovery(record); ok {
		return probeKey{
			configuration: record.Configuration,
			revision:      revision,
		}, true
	}
	return probeKey{
		configuration: "task:" + record.State.ID,
		revision:      record.BackendBinding(),
	}, false
}

// scheduleBackgroundProbe launches a deduplicated, concurrency-capped background probe without blocking the caller.
func (s *Service) scheduleBackgroundProbe(key probeKey, spec OrchestratorLaunchSpec) {
	prober, ok := s.managed.drivers[spec.Settings.Backend.Driver].(CatalogProber)
	if !ok || !prober.SupportsCatalogProbe(spec.Settings) {
		return
	}
	oc := &s.managed.catalog
	oc.mu.Lock()
	if oc.inFlight[key] != nil {
		oc.mu.Unlock()
		return
	}
	if err := s.enterChat(); err != nil {
		oc.mu.Unlock()
		return
	}
	call := s.startProbeLocked(key, spec, prober, true, true)
	oc.inFlight[key] = call
	oc.mu.Unlock()
}

// runCatalogProbe runs or joins a single-flight stateless catalog probe, honoring caller cancellation.
func (s *Service) runCatalogProbe(
	ctx context.Context,
	key probeKey,
	spec OrchestratorLaunchSpec,
	saveToStore bool,
) (chat.CatalogSnapshot, error) {
	prober, ok := s.managed.drivers[spec.Settings.Backend.Driver].(CatalogProber)
	if !ok || !prober.SupportsCatalogProbe(spec.Settings) {
		return chat.CatalogSnapshot{}, workbench.InvalidError{
			Cause: errors.New("model catalog refresh is not supported for this orchestrator"),
			Field: configurationField,
		}
	}
	oc := &s.managed.catalog
	oc.mu.Lock()
	call := oc.inFlight[key]
	if call != nil {
		call.waiters++
	} else {
		if err := s.enterChat(); err != nil {
			oc.mu.Unlock()
			return chat.CatalogSnapshot{}, err
		}
		call = s.startProbeLocked(key, spec, prober, false, saveToStore)
		oc.inFlight[key] = call
	}
	oc.mu.Unlock()

	select {
	case <-call.done:
		if call.probeErr != nil {
			return chat.CatalogSnapshot{}, workbench.UpstreamError{Cause: call.probeErr}
		}
		if call.saveErr != nil {
			return chat.CatalogSnapshot{}, call.saveErr
		}
		return call.catalog.Clone(), nil
	case <-ctx.Done():
		oc.mu.Lock()
		call.waiters--
		if call.waiters == 0 {
			if oc.inFlight[key] == call {
				delete(oc.inFlight, key)
			}
			call.cancel()
		}
		oc.mu.Unlock()
		return chat.CatalogSnapshot{}, ctx.Err()
	}
}

// startProbeLocked launches the tracked single-flight probe goroutine; caller holds oc.mu and s.actors admission.
func (s *Service) startProbeLocked(
	key probeKey,
	spec OrchestratorLaunchSpec,
	prober CatalogProber,
	background, saveToStore bool,
) *probeCall {
	oc := &s.managed.catalog
	probeCtx, cancel := context.WithTimeout(context.Background(), catalogProbeTimeout)
	call := &probeCall{
		done:     make(chan struct{}),
		cancel:   cancel,
		waiters:  1,
		catalog:  chat.CatalogSnapshot{},
		stampMS:  0,
		probeErr: nil,
		saveErr:  nil,
	}
	go func() {
		defer s.actors.Done()
		var watch sync.WaitGroup
		watch.Go(func() {
			select {
			case <-s.shutdown:
				cancel()
			case <-probeCtx.Done():
			}
		})
		defer func() {
			cancel()
			watch.Wait()
			oc.mu.Lock()
			backgroundOnly := background && call.waiters == 1
			if oc.inFlight[key] == call {
				delete(oc.inFlight, key)
			}
			oc.mu.Unlock()
			if backgroundOnly {
				s.logBackgroundProbeFailure(probeCtx, spec.Configuration, call.probeErr, call.saveErr)
			}
			close(call.done)
		}()
		s.executeCatalogProbe(probeCtx, key, spec, prober, background, saveToStore, call)
	}()
	return call
}

// executeCatalogProbe runs one bounded driver probe and optionally saves its catalog to durable storage.
func (s *Service) executeCatalogProbe(
	probeCtx context.Context,
	key probeKey,
	spec OrchestratorLaunchSpec,
	prober CatalogProber,
	background, saveToStore bool,
	call *probeCall,
) {
	if background {
		oc := &s.managed.catalog
		select {
		case oc.bgSem <- struct{}{}:
			defer func() { <-oc.bgSem }()
		case <-probeCtx.Done():
			call.probeErr = probeCtx.Err()
			return
		}
	}
	snapshot, err := prober.ProbeModelCatalog(probeCtx, spec.Settings)
	call.stampMS = time.Now().UnixMilli()
	if err != nil {
		call.probeErr = err
		return
	}
	call.catalog = snapshot.Clone()
	if !saveToStore || len(call.catalog.Models) == 0 || s.managed.services.Store == nil {
		return
	}
	if key.revision != "" && s.managed.services.Catalog != nil &&
		s.managed.services.Catalog.ManagedLaunchCatalog().Revision != key.revision {
		return
	}
	call.saveErr = s.managed.services.Store.SaveOrchestratorCatalog(probeCtx, OrchestratorCatalogUpdate{
		Configuration:  spec.Configuration,
		BackendBinding: spec.Settings.BackendBinding(),
		Catalog:        call.catalog,
		ObservedAtMS:   call.stampMS,
	})
}

// logBackgroundProbeFailure records a structured warning when a background-only probe fails outside shutdown.
func (s *Service) logBackgroundProbeFailure(ctx context.Context, configuration string, probeErr, saveErr error) {
	var stage string
	var err error
	switch {
	case probeErr != nil:
		stage = probeStageProbe
		err = probeErr
	case saveErr != nil:
		stage = probeStageSave
		err = saveErr
	default:
		return
	}
	select {
	case <-s.shutdown:
		if errors.Is(err, context.Canceled) {
			return
		}
	default:
	}
	slog.WarnContext(
		ctx,
		backgroundCatalogProbeFailedLog,
		configurationField, configuration,
		"stage", stage,
		"error", err,
	)
}

// findOrchestratorSpec looks up one configured orchestrator spec by name.
func findOrchestratorSpec(specs []OrchestratorLaunchSpec, name string) (OrchestratorLaunchSpec, bool) {
	for i := range specs {
		if specs[i].Configuration == name {
			return specs[i], true
		}
	}
	return OrchestratorLaunchSpec{}, false
}
