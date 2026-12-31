package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// managedRuntime owns managed chat actors, drivers, and deferred startup recovery entries.
type managedRuntime struct {
	services     ManagedServices               // Ports wired during daemon composition.
	drivers      map[driver.Kind]ManagedDriver // Registered managed-capable drivers by kind.
	catalog      orchestratorCatalog           // Single-flight coordinator for stateless catalog probes.
	mu           sync.Mutex                    // Guards the actor registry, release failures, and output barriers.
	handles      map[string]*chatActor         // Active managed chat actors keyed by task ID.
	closeFailure map[string]error              // Unresolved lifecycle closes, keyed by managed task ID.
	pending      []branch.Generation           // Recoverable chats deferred until the MCP listener starts.
}

// ConfigureManaged installs the daemon's managed execution ports before restore.
func (s *Service) ConfigureManaged(services ManagedServices) {
	s.managed.services = services
	s.managed.drivers = make(map[driver.Kind]ManagedDriver)
	s.managed.catalog = newOrchestratorCatalog()
	s.managed.handles = make(map[string]*chatActor)
	s.managed.closeFailure = make(map[string]error)
	for k, d := range s.drivers {
		if capable, ok := d.(ManagedDriver); ok {
			s.RegisterManaged(k, capable)
		}
	}
}

// RegisterManaged registers a content-free launch adapter during composition.
func (s *Service) RegisterManaged(kind driver.Kind, d ManagedDriver) { s.managed.drivers[kind] = d }

// enterChat joins daemon draining before doing any durable admission.
func (s *Service) enterChat() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return errClosing
	}
	s.actors.Add(1)
	return nil
}

// CreateChat returns after durable admission, before preparation or any process work.
func (s *Service) CreateChat(ctx context.Context, i chat.Intent, in workbench.Create) (chat.Receipt, error) {
	if err := s.enterChat(); err != nil {
		return chat.Receipt{}, err
	}
	defer s.actors.Done()
	m := &s.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	services := m.services
	// Snapshot the catalog selection and register the in-flight creation under s.mu so a concurrent
	// SweepManagedAgents waits for ReserveChat before querying durable SQLite references.
	s.mu.Lock()
	settings, initial, err := services.Catalog.ManagedLaunch(in.Configuration, in.Revision, in.Workflow)
	if err != nil {
		s.mu.Unlock()
		return chat.Receipt{}, workbench.ConflictError{
			Cause:   err,
			Field:   configurationField,
			Current: mo.None[chat.State](),
		}
	}
	settings.LaunchOverride = in.LaunchOverride
	createDone := make(chan struct{})
	s.managedCreateDone = createDone
	s.managedCreateKind = settings.Backend.Driver
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.managedCreateDone = nil
		s.managedCreateKind = ""
		s.mu.Unlock()
		close(createDone)
	}()
	run := mo.None[workflow.Run]()
	if def, ok := initial.Get(); ok {
		run = mo.Some(services.Workflows.PrepareWorkflow(def))
	}
	proof := services.Bindings.IssueBinding()
	receipt, replayed, registered, err := services.Store.ReserveChat(ctx, i, Reservation{
		Configuration: in.Configuration,
		Origin:        in.Origin,
		Project:       in.Project,
		WorktreeID:    in.WorktreeID,
		Settings:      settings,
		Run:           run,
	}, proof.Verifier)
	if err != nil || replayed {
		proof.Retire()
		return receipt, err
	}
	if registered {
		s.live.NotifyWorkspaceChanged()
	}
	initialSettings := int64(0)
	if in.LaunchOverride.IsSome() {
		initialSettings = 1
	}
	s.startChat(ctx, receipt.TaskID, receipt.Epoch, proof, initialSettings)
	return receipt, nil
}

// change constructs a no-op ManagedChange initialized with the current record snapshot.
func change(r ManagedRecord) ManagedChange {
	return ManagedChange{
		OutputOnly:          false,
		Record:              r,
		Uploads:             nil,
		Bind:                "",
		Title:               "",
		Revoke:              false,
		Event:               "",
		Item:                chat.Item{},
		FinishOpen:          "",
		FinishInput:         "",
		Following:           mo.None[ManagedRecord](),
		Pending:             mo.None[chat.Message](),
		Restored:            nil,
		Remove:              false,
		ActionResult:        "",
		ActionError:         "",
		CompactionResult:    "",
		CompactionError:     "",
		Workflow:            mo.None[workflow.Run](),
		NewCorrection:       mo.None[chat.Correction](),
		UpdatedCorrection:   mo.None[chat.Correction](),
		AuthorizeCorrection: "",
		PlaceCorrections:    false,
		ReturnedAttempt:     false,
		SaveDefault:         mo.None[OrchestratorDefaultUpdate](),
		SaveCatalog:         mo.None[OrchestratorCatalogUpdate](),
	}
}

// CommandChat orders open and input admission with handle installation and retirement.
func (s *Service) CommandChat(ctx context.Context, i chat.Intent, req chat.Request) (chat.Receipt, error) {
	if err := s.enterChat(); err != nil {
		return chat.Receipt{}, err
	}
	defer s.actors.Done()
	m := &s.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.beforeCommand(ctx, i.Target); err != nil {
		return chat.Receipt{}, err
	}
	a := m.handles[i.Target]
	var proof ManagedProof
	var prepared, dispatch bool
	var initialSettings int64
	receipt, replayed, err := m.services.Store.ChangeChat(
		ctx,
		i.Target,
		mo.Some(i.ForCorrection(req.CorrectionID)),
		mo.EmptyableToOption(req.CorrectionID),
		func(r ManagedRecord) (ManagedChange, error) {
			v := r.State
			if err := m.checkCommand(v, i.Kind); err != nil {
				return ManagedChange{}, err
			}
			c := change(r)
			switch i.Kind {
			case chat.Rename:
				c.Title = strings.TrimSpace(req.Text)
			case chat.Open:
				if v.Status == chat.Starting && a != nil {
					return ManagedChange{}, nil
				}
				if !v.CanOpen() {
					return ManagedChange{}, unavailable(v)
				}
				c, proof = m.openChat(c)
			default:
				admitted, err := m.admit(r, a, i, req, &proof)
				prepared = admitted.Record.State.Version.AttemptID > r.State.Version.AttemptID
				dispatch = i.Kind == chat.Compact && admitted.Record.State.ReadyForCompaction()
				admitted.Uploads = req.Images
				initialSettings = admitted.Record.State.Controls.SettingsRevision
				return admitted, err
			}
			initialSettings = c.Record.State.Controls.SettingsRevision
			return c, nil
		},
	)
	if err != nil || replayed {
		if proof.Retire != nil {
			proof.Retire()
		}
		return receipt, err
	}
	s.invalidateSuggestion(i.Target, prepared)
	s.cancelInitialTitle(i)
	if proof.Retire != nil {
		s.startChat(ctx, i.Target, receipt.Epoch, proof, initialSettings)
	} else {
		s.live.ExecutionCommitted(i.Target)
		wakeChat(a, receipt, prepared || dispatch)
	}
	return receipt, nil
}

// checkCommand prevents a new generation from replacing one whose lifecycle close is unverified.
func (m *managedRuntime) checkCommand(v chat.State, kind string) error {
	if kind == chat.Rename {
		return nil
	}
	if cause := m.closeFailure[v.ID]; cause != nil {
		v.Blocked = true
		_, err := rejected(v, "task", cause)
		return err
	}
	if v.Stopping {
		return unavailable(v)
	}
	return nil
}

// openChat binds operator and recovery opens to a fresh handle epoch in the admission transaction.
func (m *managedRuntime) openChat(c ManagedChange) (ManagedChange, ManagedProof) {
	proof := m.services.Bindings.IssueBinding()
	c.Bind = proof.Verifier
	v := &c.Record.State
	v.Status = chat.Starting
	v.Diagnostic = ""
	v.Blocked = false
	v.LaunchFailed = false
	prev := v.Controls.Capabilities
	v.Controls.Capabilities = chat.Capabilities{
		Images:          prev.Images,
		SteerImages:     false,
		Revision:        0,
		Effective:       mo.None[chat.Selection](),
		Models:          prev.Models,
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     true,
		ImageKnown:      prev.ImageKnown,
	}
	return c, proof
}

// wakeChat dispatches committed claims independently of the triggering receipt.
func wakeChat(a *chatActor, r chat.Receipt, prepared bool) {
	if a != nil && (prepared || needsDispatch(r)) {
		a.wake()
	}
}

// needsDispatch reports whether a committed receipt requires the actor to wake and execute work.
func needsDispatch(r chat.Receipt) bool {
	switch r.Kind {
	case chat.Settings, chat.SteerHold, chat.SteerSave, chat.SteerCancel, chat.SteerWithdraw:
		return true
	}
	return r.Disposition == chat.Admitted &&
		(r.Kind == chat.Steer || r.Kind == chat.Native)
}

// startChat is called under the managed admission lock. A prior generation
// must finish releasing its process before another can open the same native ID.
func (s *Service) startChat(
	ctx context.Context,
	id string,
	epoch int64,
	proof ManagedProof,
	initialSettings int64,
) {
	m := &s.managed
	prior := m.handles[id]
	a := &chatActor{
		manager:                s,
		id:                     id,
		epoch:                  epoch,
		proof:                  proof,
		events:                 make(chan DriverEvent),
		deltas:                 chatDeltas{},
		thinking:               thinkingStream{},
		barriers:               nil,
		input:                  make(chan struct{}, 1),
		done:                   make(chan struct{}),
		record:                 ManagedRecord{},
		handle:                 nil,
		fault:                  nil,
		jobs:                   make(chan chatJob, 1),
		busy:                   false,
		steering:               steeringJob{},
		openBlocks:             nil,
		pendingCaps:            mo.None[chat.Capabilities](),
		skillDeadline:          nil,
		backgroundAttempt:      0,
		startupStatusPublished: false,
		openStartedAt:          time.Time{},
		appliedSettings:        initialSettings,
		stop:                   make(chan stopRequest, 1),
		refresh:                make(chan refreshRequest),
		refreshWaiter:          nil,
		forceClosing:           false,
		stopErr:                nil,
		cancelWork:             nil,
	}
	m.handles[id] = a
	s.live.ExecutionCommitted(id)
	s.actors.Go(func() {
		defer close(a.done)
		defer func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.handles[id] == a {
				delete(m.handles, id)
			}
		}()
		if prior != nil {
			<-prior.done
		}
		a.run(context.WithoutCancel(ctx))
	})
}

// Generation identifies the same managed work for Stop review and deferred recovery.
func (r ManagedRecord) Generation() branch.Generation {
	var action string
	if active, ok := r.State.Active.Get(); ok && active.Kind == chat.Native {
		action = active.ID
	} else if r.State.Compacting() {
		action = r.State.Compaction.OrEmpty()
	}
	return branch.Generation{
		ID:      r.State.ID,
		Epoch:   r.State.Epoch,
		Attempt: r.State.Version.AttemptID,
		Action:  action,
	}
}

// canRecover reports whether a conversation may resume automatically after a daemon restart.
func (r ManagedRecord) canRecover() bool {
	v := r.State
	return !v.Stopping && (v.Status == chat.Starting || v.InFlight() && v.Delivery == execution.Preparing)
}

// restoreChats runs before admission. Only a content-free launch or an input
// known not to have reached its dispatch barrier can be scheduled again.
func (s *Service) restoreChats(ctx context.Context) error {
	m := &s.managed
	if m.services.Store == nil {
		return nil
	}
	ids, err := m.services.Store.ActiveChats(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		removed, inspectErr := s.removedDuringRecovery(ctx, id)
		if inspectErr != nil {
			return inspectErr
		}
		_, _, err = m.services.Store.ChangeChat(
			ctx,
			id,
			mo.None[chat.Intent](),
			mo.None[string](),
			func(r ManagedRecord) (ManagedChange, error) {
				return m.recoverChat(r, removed)
			},
		)
		if err != nil {
			return fmt.Errorf("restore managed conversation %s: %w", id, err)
		}
	}
	return nil
}

// recoverChat reconciles interrupted work or schedules a safe reopen for the restored chat.
func (m *managedRuntime) recoverChat(r ManagedRecord, removal error) (ManagedChange, error) {
	if removal != nil {
		if !r.State.HasWork() {
			return ManagedChange{}, nil
		}
		return releaseUnavailableChat(r, removal)
	}
	if r.State.Stopping && r.State.HasWork() {
		return stopChat(r, nil, mo.None[string]()), nil
	}
	if r.canRecover() {
		m.pending = append(m.pending, r.Generation())
		return ManagedChange{}, nil
	}
	if r.State.InFlight() {
		return failChat(r, errors.New(stdioLost)), nil
	}
	c := releaseChat(r)
	abandonCompaction(&c, r.State, true)
	return c, nil
}

// removedDuringRecovery checks filesystem liveness outside the writer transaction.
func (s *Service) removedDuringRecovery(ctx context.Context, id string) (removal, readErr error) {
	var record ManagedRecord
	_, _, err := s.managed.services.Store.ChangeChat(ctx, id, mo.None[chat.Intent](),
		mo.None[string](),
		func(r ManagedRecord) (ManagedChange, error) {
			record = r
			return ManagedChange{}, nil
		})
	if err != nil {
		return nil, err
	}
	_, err = s.chatCheckout(ctx, record)
	// Preserve existing recovery behavior for non-removal filesystem errors.
	if errors.Is(err, workspace.ErrWorktreeRemoved) {
		return err, nil
	}
	return nil, nil
}

// ResumeChats runs after the primary MCP listener is serving, never during Restore.
func (s *Service) ResumeChats(ctx context.Context) error {
	m := &s.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, pending := range m.pending {
		var proof ManagedProof
		var initialSettings int64
		receipt, _, err := m.services.Store.ChangeChat(
			ctx,
			pending.ID,
			mo.None[chat.Intent](),
			mo.None[string](),
			func(r ManagedRecord) (ManagedChange, error) {
				if r.Generation() != pending || !r.canRecover() {
					return ManagedChange{}, nil
				}
				c, binding := m.openChat(change(r))
				proof = binding
				initialSettings = c.Record.State.Controls.SettingsRevision
				return c, nil
			},
		)
		if err != nil {
			if proof.Retire != nil {
				proof.Retire()
			}
			return err
		}
		if proof.Retire != nil {
			s.startChat(ctx, pending.ID, receipt.Epoch, proof, initialSettings)
		}
	}
	m.pending = nil
	return nil
}

// releaseChat marks a conversation released and revokes its active bridge binding.
func releaseChat(r ManagedRecord) ManagedChange {
	c := change(r)
	c.Record.State.Status = chat.Released
	c.Record.State.Blocked = false
	c.Record.State.LaunchFailed = false
	abandonAction(&c)
	c.Revoke = true
	return c
}

// storageFault pins a persistence failure onto the actor and notifies fault observers.
func (a *chatActor) storageFault(ctx context.Context, err error) {
	a.fault = err
	v := a.record.State
	v.ID = a.id
	v.Epoch = a.epoch
	v.Status = chat.Failed
	v.Blocked = true
	v.Diagnostic = err.Error()
	a.manager.managed.services.Signals.PublishChatFault(v)
	slog.ErrorContext(ctx, "managed conversation storage failed", "task", a.id, "epoch", a.epoch, "error", err)
}
