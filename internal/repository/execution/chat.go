package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// returnedAttemptSentinel marks definitely-unsent attempts returned to the paused queue without failing the chat.
const returnedAttemptSentinel = "returned"

// overlayCachedCatalogTx overlays a matching cached orchestrator catalog onto provisional capabilities inside tx.
func overlayCachedCatalogTx(
	ctx context.Context,
	tx *sql.Tx,
	configuration string,
	backendBinding string,
	caps *chat.Capabilities,
) error {
	if configuration == "" {
		return nil
	}
	cached, found, err := readOrchestratorStateTx(ctx, tx, configuration)
	if err != nil {
		return err
	}
	if !found || cached.BackendBinding != backendBinding || len(cached.Catalog.Models) == 0 {
		return nil
	}
	caps.Models = cached.Catalog.Models
	caps.Images = cached.Catalog.Images
	caps.ImageKnown = cached.Catalog.ImageKnown
	caps.Provisional = true
	caps.Revision = 0
	return nil
}

// seedReserveControlsTx seeds provisional capabilities and LaunchOverride inside the ReserveChat transaction.
func seedReserveControlsTx(
	ctx context.Context,
	tx *sql.Tx,
	r uc.Reservation,
) (chat.Controls, string, error) {
	controls := chat.Controls{}
	if seedErr := overlayCachedCatalogTx(
		ctx,
		tx,
		r.Configuration,
		r.Settings.BackendBinding(),
		&controls.Capabilities,
	); seedErr != nil {
		return chat.Controls{}, "", seedErr
	}
	if override, ok := r.Settings.LaunchOverride.Get(); ok && override.Model != "" {
		controls.Desired = mo.Some(override)
		controls.SettingsRevision = 1
		if defErr := saveOrchestratorDefaultTx(ctx, tx, uc.OrchestratorDefaultUpdate{
			Configuration:  r.Configuration,
			BackendBinding: r.Settings.BackendBinding(),
			StaticSelection: chat.Selection{
				Model:    r.Settings.Choice.Model,
				Thinking: r.Settings.Choice.Thinking,
			},
			Selection: override,
		}); defErr != nil {
			return chat.Controls{}, "", defErr
		}
	}
	if len(controls.Capabilities.Models) == 0 && controls.Desired.IsNone() {
		return controls, "{}", nil
	}
	encoded, marshalErr := json.Marshal(controls)
	if marshalErr != nil {
		return chat.Controls{}, "", marshalErr
	}
	return controls, string(encoded), nil
}

// ReserveChat creates the owner, launch intent, operation and initial workflow as one unit.
func (s *Service) ReserveChat(
	ctx context.Context,
	i chat.Intent,
	r uc.Reservation,
	verifier string,
) (uc.ReserveResult, error) {
	settings, encodeErr := json.Marshal(r.Settings)
	if encodeErr != nil {
		return uc.ReserveResult{}, encodeErr
	}
	var registered bool
	result, err := s.change(ctx, mo.Some(i), func(tx *sql.Tx, receipt *chat.Receipt) (chat.State, error) {
		id, promoted, reserveErr := reserveManagedOwner(ctx, tx, r)
		registered = promoted
		if reserveErr != nil {
			return chat.State{}, reserveErr
		}
		controls, controlsJSON, seedErr := seedReserveControlsTx(ctx, tx, r)
		if seedErr != nil {
			return chat.State{}, seedErr
		}
		origin := r.Origin
		const create = `INSERT INTO managed_chats(orchestrator_id,configuration,controls) VALUES(?,?,?)`
		if _, err := tx.ExecContext(ctx, create, id, r.Configuration, controlsJSON); err != nil {
			return chat.State{}, err
		}
		const reserve = `INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES(?,?,1,0,?)`
		if _, err := tx.ExecContext(ctx, reserve, id, string(settings), chat.Starting); err != nil {
			return chat.State{}, err
		}
		if run, ok := r.Run.Get(); ok {
			receipt.RunID = run.ID
			receipt.Revision = run.Revision
			origin.CWD = origin.PhysicalCWD
			if writeErr := s.assignments.CreateStandalone(ctx, tx, id, origin, run); writeErr != nil {
				return chat.State{}, writeErr
			}
		}
		binding, bindErr := registration.BindManaged(ctx, tx, id, verifier)
		return chat.State{
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
			ID:           id,
			Stopping:     false,
			Epoch:        binding.Epoch,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 0,
			},
			Status:              chat.Starting,
			Delivery:            "",
			Outcome:             mo.None[execution.Outcome](),
			StoppedBy:           mo.None[string](),
			Diagnostic:          "",
			Blocked:             false,
			ClosedToCorrections: false,
			Controls:            controls,
			Queue:               nil,
			Compaction:          mo.None[string](),
			Active:              mo.None[chat.Action](),
			ConfiguredSelection: chat.SelectionFromStatic(r.Settings.Choice.Model, r.Settings.Choice.Thinking),
			LaunchFailed:        false,
		}, bindErr
	})
	return uc.ReserveResult{
		Receipt:    result.Receipt,
		State:      result.State,
		Replayed:   result.Replayed,
		Registered: err == nil && registered,
	}, err
}

// reserveManagedOwner verifies and persists the project and checkout in the same writer transaction.
func reserveManagedOwner(ctx context.Context, tx *sql.Tx, r uc.Reservation) (id string, registered bool, err error) {
	origin := r.Origin
	now := time.Now()
	if r.Project.Key == "" {
		return "", false, workspace.ErrProjectNotFound
	}
	registered, err = workspacetx.UpsertManagedProjectTx(ctx, tx, workspacetx.UpsertProjectParams{
		Key:          r.Project.Key,
		Name:         r.Project.Name,
		RootPath:     r.Project.RootPath,
		GitCommonDir: r.Project.GitCommonDir.OrEmpty(),
		NowMs:        now.UnixMilli(),
	})
	if err != nil {
		return "", false, err
	}
	if worktreeID, bound := r.WorktreeID.Get(); bound {
		tree, validateErr := workspacetx.ValidateReadyWorktreeTx(ctx, tx, r.Project.Key, worktreeID)
		if validateErr != nil {
			return "", false, validateErr
		}
		if origin.PhysicalCWD != tree.Path && !workspace.IsStrictlyInside(origin.PhysicalCWD, tree.Path) {
			return "", false, workspace.ErrWorktreeNotFound
		}
	}
	if checkoutErr := checkExecutionCheckout(ctx, tx, origin.PhysicalCWD, r.WorktreeID); checkoutErr != nil {
		return "", false, checkoutErr
	}
	id, err = registration.CreateManaged(ctx, tx, origin.CWD, origin.PhysicalCWD, origin.GitCommonDir, now)
	if err != nil {
		return "", false, err
	}
	if r.WorktreeID.IsSome() {
		const bind = "UPDATE orchestrators SET worktree_id=? WHERE id=?"
		if _, bindErr := tx.ExecContext(ctx, bind, r.WorktreeID, id); bindErr != nil {
			return "", false, bindErr
		}
	}
	return id, registered, nil
}

// ChangeChat makes evidence and admission decisions on the writer. Independent
// workflow and action appends never invalidate the execution revision.
func (s *Service) ChangeChat(
	ctx context.Context,
	id string,
	i mo.Option[chat.Intent],
	target mo.Option[string],
	decide uc.ChatDecision,
) (uc.ChangeResult, error) {
	return s.change(ctx, i, func(tx *sql.Tx, receipt *chat.Receipt) (chat.State, error) {
		r, err := readChat(ctx, tx, id)
		if err != nil {
			return chat.State{}, err
		}
		if inputErr := s.loadDecisionInputs(ctx, tx, i, target, &r); inputErr != nil {
			return chat.State{}, inputErr
		}
		kind := i.OrEmpty().Kind
		c, err := decide(r)
		if err != nil {
			return chat.State{}, err
		}
		if c.Record.State.ID == "" {
			return r.State, nil
		}
		if checkoutErr := checkManagedEffectCheckout(ctx, tx, kind, r, c); checkoutErr != nil {
			return chat.State{}, checkoutErr
		}
		if workflowErr := s.writeChatWorkflow(ctx, tx, r, c, receipt); workflowErr != nil {
			return chat.State{}, workflowErr
		}
		if c.Record.State.Version.AttemptID > r.State.Version.AttemptID {
			receipt.ItemID = c.Record.Messages[0].ID
		}
		if pending, ok := c.Pending.Get(); ok {
			receipt.ItemID = pending.ID
			receipt.Revision = pending.Revision
		}
		if c.Bind != "" {
			if seedErr := overlayCachedCatalogTx(
				ctx,
				tx,
				r.Configuration,
				r.BackendBinding(),
				&c.Record.State.Controls.Capabilities,
			); seedErr != nil {
				return chat.State{}, seedErr
			}
		}
		stamp := time.Now().UnixMilli()
		state, err := storeChat(ctx, tx, r, c, stamp, receipt)
		if err != nil {
			return state, err
		}
		return state, commitCoordinates(ctx, tx, receipt, c, state, kind, stamp)
	})
}

// loadDecisionInputs verifies admission guards and loads the requested target in the same writer snapshot.
func (s *Service) loadDecisionInputs(
	ctx context.Context, tx *sql.Tx, i mo.Option[chat.Intent], target mo.Option[string], r *uc.ManagedRecord,
) error {
	if i.IsSome() {
		if err := taskroot.CheckGuard(ctx, tx, r.State.ID); err != nil {
			return err
		}
	}
	kind := i.OrEmpty().Kind
	if chat.MayExecute(kind) && kind != chat.Edit {
		if err := checkExecutionCheckout(ctx, tx, r.CWD, r.WorktreeID); err != nil {
			return err
		}
	}
	if id, found := target.Get(); found {
		r.TargetCorrection = r.HeadCorrection
		if r.HeadCorrection.OrEmpty().ID != id {
			var err error
			r.TargetCorrection, err = viewrow.TargetCorrection(ctx, tx, r.State.ID, id)
			return err
		}
	}
	if kind == chat.Workflow {
		var err error
		r.Run, err = s.assignments.ActiveStandalone(ctx, tx, r.State.ID)
		return err
	}
	return nil
}

// checkManagedEffectCheckout catches internal claims, edit releases, and same-attempt Steer grants.
func checkManagedEffectCheckout(
	ctx context.Context, tx *sql.Tx, kind string, prev uc.ManagedRecord, change uc.ManagedChange,
) error {
	if chat.MayExecute(kind) && kind != chat.Edit {
		return nil // These commands were checked before the writer decision.
	}
	next := change.Record.State
	if change.AuthorizeCorrection != "" {
		if err := checkExecutionCheckout(ctx, tx, prev.CWD, prev.WorktreeID); err != nil {
			return errors.Join(uc.ErrStaleHandle, err)
		}
	}
	if change.Bind != "" || change.Following.IsSome() || next.Version.AttemptID > prev.State.Version.AttemptID ||
		(prev.State.Controls.EditOwner != "" && next.Controls.EditOwner == "" && change.Pending.IsSome() && !change.Remove) {
		return checkExecutionCheckout(ctx, tx, prev.CWD, prev.WorktreeID)
	}
	return nil
}

// writeChatWorkflow applies an admitted workflow choice and records the resulting revision.
func (s *Service) writeChatWorkflow(
	ctx context.Context, tx *sql.Tx, r uc.ManagedRecord, c uc.ManagedChange, receipt *chat.Receipt,
) error {
	next, changed := c.Workflow.Get()
	if !changed {
		return nil
	}
	origin := delegation.Origin{
		Initiator:    config.Orchestrator,
		CWD:          r.CWD,
		PhysicalCWD:  r.CWD,
		GitCommonDir: r.GitCommonDir,
	}
	var err error
	if prior, replacing := c.Record.Run.Get(); replacing {
		err = s.assignments.ReplaceStandalone(ctx, tx, r.State.ID, origin, prior, next)
	} else {
		err = s.assignments.CreateStandalone(ctx, tx, r.State.ID, origin, next)
	}
	if err != nil {
		return err
	}
	receipt.RunID, receipt.Revision = next.ID, next.Revision
	return nil
}

// readChat loads the current managed conversation for ordinary execution, excluding archived chats.
func readChat(ctx context.Context, tx *sql.Tx, id string) (uc.ManagedRecord, error) {
	return readChatRecord(ctx, tx, id, false)
}

// readChatRecord includes archived records only for lifecycle inspection.
func readChatRecord(ctx context.Context, tx *sql.Tx, id string, inspectArchived bool) (uc.ManagedRecord, error) {
	const query = `SELECT o.archived_at_ms IS NOT NULL,o.physical_cwd,o.managed_epoch,mc.configuration,
 c.settings,coalesce(c.prepared,''),
 coalesce(c.native_id,''),c.provisional_id,
 c.revision,c.attempt_id,c.status,coalesce(c.diagnostic,''),c.launch_failed,
 o.git_common_dir,o.worktree_id,coalesce(w.path,''),coalesce(w.status=?,0),
 coalesce(a.queued,0),coalesce(a.selection,'{}'),
 coalesce(nullif(a.delivery,'` + returnedAttemptSentinel + `'),''),nullif(a.outcome,'` + returnedAttemptSentinel + `'),
 CASE WHEN a.outcome='` + returnedAttemptSentinel + `' THEN NULL ELSE a.stopped_by END,
 EXISTS(SELECT 1 FROM managed_calls t JOIN session_activity e ON e.call_id=t.id AND e.phase='` +
		string(delegation.ToolEffect) + `' WHERE t.owner=c.owner AND t.attempt_id=c.attempt_id)
 FROM managed_conversations c JOIN orchestrators o ON o.id=c.owner
 JOIN managed_chats mc ON mc.orchestrator_id=c.owner
 LEFT JOIN managed_attempts a ON a.owner=c.owner AND a.id=c.attempt_id
 LEFT JOIN worktrees w ON w.id=o.worktree_id
 WHERE c.owner=?`
	var r uc.ManagedRecord
	var settings, prepared, selection []byte
	var archived bool
	v := &r.State
	v.ID = id
	err := tx.QueryRowContext(ctx, query, workspace.WorktreeStatusRemoved, id).
		Scan(&archived, &r.CWD, &v.Epoch, &r.Configuration, &settings, &prepared, &r.NativeID, &r.ProvisionalID,
			&v.Version.Revision, &v.Version.AttemptID, &v.Status, &v.Diagnostic, &v.LaunchFailed,
			&r.GitCommonDir, &r.WorktreeID,
			&r.WorktreePath, &r.WorktreeRemoved,
			&r.Queued, &selection, &v.Delivery, &v.Outcome, &v.StoppedBy, &r.Evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return r, chat.ErrUnknown
	}
	if err != nil {
		return r, err
	}
	if archived && !inspectArchived {
		return r, chat.ErrArchived
	}
	if v.Delivery == execution.Preparing || v.InFlight() || v.Delivery == execution.Dispatching {
		const members = `SELECT m.id,m.revision,m.body,m.images,m.binding FROM managed_members g
 JOIN managed_messages m ON m.owner=g.owner AND m.id=g.message_id
 WHERE g.owner=? AND g.attempt_id=? ORDER BY g.position`
		r.Messages, err = viewrow.Messages(ctx, tx, members, id, v.Version.AttemptID)
		if err != nil {
			return r, err
		}
	}
	if writeErr := json.Unmarshal(settings, &r.Settings); writeErr != nil {
		return r, writeErr
	}
	v.ConfiguredSelection = chat.SelectionFromStatic(r.Settings.Choice.Model, r.Settings.Choice.Thinking)
	if decodeErr := json.Unmarshal(selection, &r.Selection); decodeErr != nil {
		return r, decodeErr
	}
	if readErr := readChatControls(ctx, tx, &r); readErr != nil {
		return r, readErr
	}
	if len(prepared) > 0 {
		err = json.Unmarshal(prepared, &r.Prepared)
	}
	return r, err
}

// readChatControls loads Queue controls and correction head for execution.
func readChatControls(ctx context.Context, tx *sql.Tx, r *uc.ManagedRecord) error {
	v := &r.State
	if _, err := viewrow.Controls(ctx, tx, v); err != nil {
		return err
	}
	if v.Version.AttemptID > 0 && (v.InFlight() || v.Delivery == execution.Preparing) {
		var err error
		r.HeadCorrection, err = viewrow.HeadCorrection(ctx, tx, v.ID, v.Version.AttemptID)
		if err != nil {
			return err
		}
		if head, ok := r.HeadCorrection.Get(); ok {
			v.Active = mo.Some(head.Action)
		}
	}
	return nil
}

// storeChat orders prior outcomes and placements before posting any successor's positions.
func storeChat(
	ctx context.Context,
	tx *sql.Tx,
	prev uc.ManagedRecord,
	c uc.ManagedChange,
	stamp int64,
	receipt *chat.Receipt,
) (chat.State, error) {
	r := c.Record
	v := r.State
	id := v.ID
	if err := storeChatBinding(ctx, tx, &v, c); err != nil {
		return v, err
	}
	if c.Title != "" {
		const rename = `UPDATE managed_chats SET title=?, title_source=? WHERE orchestrator_id=?`
		// A title edit is independent of the current attempt and its live fault.
		_, err := tx.ExecContext(ctx, rename, c.Title, chat.TitleSourceManual, id)
		return v, err
	}
	if err := persistAttempt(ctx, tx, prev.State, r, c.ReturnedAttempt, receipt); err != nil {
		return v, err
	}
	if following, ok := c.Following.Get(); ok {
		if err := persistAttempt(ctx, tx, v, following, false, receipt); err != nil {
			return v, err
		}
		v = following.State
	}
	if err := finishControlReceipts(ctx, tx, c, prev.State); err != nil {
		return v, err
	}
	v, err := storeChatActivity(ctx, tx, prev, c, v, stamp)
	if err != nil {
		return v, err
	}
	if ctrlErr := storeControls(ctx, tx, c, prev.State, v); ctrlErr != nil {
		return v, ctrlErr
	}
	if defUpdate, ok := c.SaveDefault.Get(); ok {
		if defErr := saveOrchestratorDefaultTx(ctx, tx, defUpdate); defErr != nil {
			return v, defErr
		}
	}
	if catUpdate, ok := c.SaveCatalog.Get(); ok {
		if catUpdate.ObservedAtMS == 0 {
			catUpdate.ObservedAtMS = stamp
		}
		if catErr := saveOrchestratorCatalogTx(ctx, tx, catUpdate); catErr != nil {
			return v, catErr
		}
	}
	return v, nil
}

// storeChatBinding updates the bridge owner without changing conversation identity.
func storeChatBinding(ctx context.Context, tx *sql.Tx, v *chat.State, c uc.ManagedChange) error {
	if c.Bind != "" {
		binding, err := registration.BindManaged(ctx, tx, v.ID, c.Bind)
		if err != nil {
			return err
		}
		v.Epoch = binding.Epoch
	}
	if c.Revoke {
		return registration.RevokeManaged(ctx, tx, delegation.ManagedBinding{
			Owner:             v.ID,
			Epoch:             v.Epoch,
			AutomaticDelivery: false,
		})
	}
	return nil
}

// storeChatActivity publishes terminal and correction facts before a successor's conversation positions.
func storeChatActivity(
	ctx context.Context, tx *sql.Tx, prev uc.ManagedRecord, c uc.ManagedChange, v chat.State, stamp int64,
) (chat.State, error) {
	r := c.Record
	if c.FinishInput == "" {
		// Write the last output replacement before publishing the following safe break.
		var err error
		v, err = updateConversation(ctx, tx, prev.State, c, v)
		if err != nil {
			return v, err
		}
	}
	steeringChanged, err := storeSteering(ctx, tx, prev, c, stamp)
	if err != nil {
		return v, err
	}
	if c.FinishInput != "" {
		if writeErr := ordinaryTerminal(ctx, tx, c, v.Controls.QueueRevision, stamp); writeErr != nil {
			return v, writeErr
		}
		v, err = updateConversation(ctx, tx, prev.State, c, v)
		if err != nil {
			return v, err
		}
	}
	if r.State.Version.AttemptID > prev.State.Version.AttemptID {
		if writeErr := postOrdinary(ctx, tx, r, stamp); writeErr != nil {
			return v, writeErr
		}
	}
	if following, ok := c.Following.Get(); ok {
		if writeErr := postOrdinary(ctx, tx, following, stamp); writeErr != nil {
			return v, writeErr
		}
	}
	if steeringChanged {
		v.Controls.SteeringRevision++
	}
	return v, nil
}

// persistAttempt records the claim revision with a new attempt and sets the initial title only when native delivery
// first becomes certain. A preceding explicit rename is already authoritative.
func persistAttempt(
	ctx context.Context,
	tx *sql.Tx,
	prev chat.State,
	r uc.ManagedRecord,
	returned bool,
	receipt *chat.Receipt,
) error {
	v := r.State
	id := v.ID
	if returned {
		const markReturned = `UPDATE managed_attempts
 SET delivery=?,outcome=?,stopped_by=NULL,closed_to_corrections=1 WHERE owner=? AND id=?`
		_, err := tx.ExecContext(
			ctx,
			markReturned,
			returnedAttemptSentinel,
			returnedAttemptSentinel,
			id,
			v.Version.AttemptID,
		)
		return err
	}
	if v.Delivery == execution.Acknowledged && prev.Delivery != execution.Acknowledged {
		if err := persistInitialTitle(ctx, tx, r, receipt); err != nil {
			return err
		}
	}
	if v.Version.AttemptID > prev.Version.AttemptID {
		return insertAttemptTx(ctx, tx, id, r)
	}
	if v.Delivery != prev.Delivery || v.Outcome != prev.Outcome || v.StoppedBy != prev.StoppedBy ||
		v.ClosedToCorrections != prev.ClosedToCorrections {
		const update = `UPDATE managed_attempts
 SET delivery=?,outcome=?,stopped_by=?,closed_to_corrections=? WHERE owner=? AND id=?`
		if _, err := tx.ExecContext(
			ctx,
			update,
			v.Delivery,
			v.Outcome,
			v.StoppedBy,
			v.ClosedToCorrections,
			id,
			v.Version.AttemptID,
		); err != nil {
			return err
		}
	}
	return nil
}

// persistInitialTitle records turn acceptance and writes the fallback title once for the first acknowledged attempt.
func persistInitialTitle(ctx context.Context, tx *sql.Tx, r uc.ManagedRecord, receipt *chat.Receipt) error {
	if err := recordInstructions(ctx, tx, r, execution.TurnAccepted); err != nil {
		return err
	}
	const initialTitle = `UPDATE managed_chats SET title=?, title_source=? WHERE orchestrator_id=? AND title IS NULL`
	res, err := tx.ExecContext(ctx, initialTitle, r.Messages[0].Title(), chat.TitleSourceFallback, r.State.ID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected > 0 && receipt != nil && receipt.InitialTitleAttempt == 0 {
		receipt.InitialTitleAttempt = r.State.Version.AttemptID
	}
	return nil
}

// insertAttemptTx writes a newly claimed attempt and its ordered message members.
func insertAttemptTx(ctx context.Context, tx *sql.Tx, id string, r uc.ManagedRecord) error {
	v := r.State
	selection, err := json.Marshal(r.Selection)
	if err != nil {
		return err
	}
	// Both a standalone claim and a settlement successor carry post-claim controls on their new record.
	queueRevision := mo.TupleToOption(v.Controls.QueueRevision, r.Queued)
	const create = `INSERT INTO managed_attempts(owner,id,delivery,stopped_by,queued,selection,queue_revision)
 VALUES(?,?,?,?,?,?,?)`
	if _, err = tx.ExecContext(
		ctx,
		create,
		id,
		v.Version.AttemptID,
		v.Delivery,
		v.StoppedBy,
		r.Queued,
		string(selection),
		queueRevision,
	); err != nil {
		return err
	}
	const add = `INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id) VALUES(?,?,?,?,?)`
	for n, m := range r.Messages {
		if writeErr := writeMessage(ctx, tx, id, m, false); writeErr != nil {
			return writeErr
		}
		if _, err = tx.ExecContext(ctx, add, id, v.Version.AttemptID, n, m.ID, r.Instruction(n).ID); err != nil {
			return err
		}
	}
	return nil
}

// recordInstructions gives each member its own cursor and matching acceptance key.
func recordInstructions(ctx context.Context, tx *sql.Tx, r uc.ManagedRecord, kind execution.EventKind) error {
	for n := range r.Messages {
		if err := activity.Managed(ctx, tx, r.State.ID, kind, r.Instruction(n), ""); err != nil {
			return err
		}
	}
	return nil
}

// updateConversation advances the revision optimistically, records its event, and closes receipts.
func updateConversation(
	ctx context.Context,
	tx *sql.Tx,
	prev chat.State,
	c uc.ManagedChange,
	v chat.State,
) (chat.State, error) {
	id := v.ID
	r := c.Record
	var prepared string
	if c.Event == execution.LaunchBound {
		b, err := json.Marshal(r.Prepared)
		if err != nil {
			return v, err
		}
		prepared = string(b)
	}
	usage, known := v.ContextUsage.Get()
	su := newSessionUsageBindings(v.SessionUsage)
	const update = `UPDATE managed_conversations SET context_used_tokens=?,context_limit_tokens=?,
 usage_total_tokens=?,usage_input_tokens=?,usage_output_tokens=?,usage_cached_input_tokens=?,
 usage_cost_amount=?,usage_cost_currency=?,
 revision=revision+1,attempt_id=?,status=?,diagnostic=nullif(?,''),launch_failed=?,
 native_id=nullif(?,''),provisional_id=?,prepared=coalesce(nullif(?,''),prepared)
 WHERE owner=? AND revision=? AND attempt_id=?`
	res, err := tx.ExecContext(
		ctx,
		update,
		usage.UsedTokens,
		mo.TupleToOption(usage.LimitTokens, known),
		su.total,
		su.input,
		su.output,
		su.cachedInput,
		su.costAmount,
		su.costCurrency,
		v.Version.AttemptID,
		v.Status,
		v.Diagnostic,
		v.LaunchFailed,
		r.NativeID,
		r.ProvisionalID,
		prepared,
		id,
		prev.Version.Revision,
		prev.Version.AttemptID,
	)
	if err != nil {
		return v, err
	}
	if n, countErr := res.RowsAffected(); countErr != nil || n != 1 {
		return v, fmt.Errorf("stale chat %s: %w", id, errors.Join(uc.ErrStaleHandle, countErr))
	}
	switch {
	case c.Event == execution.InputSent:
		if writeErr := recordInstructions(ctx, tx, r, c.Event); writeErr != nil {
			return v, writeErr
		}
	case c.Event != "":
		var outcome execution.Outcome
		if c.FinishInput != "" {
			outcome = r.State.Outcome.OrEmpty()
		} else if c.FinishOpen == chat.Failed {
			outcome = execution.Failed
		}
		if writeErr := activity.Managed(ctx, tx, id, c.Event, c.Item, outcome); writeErr != nil {
			return v, writeErr
		}
	}
	if writeErr := finishReceipts(ctx, tx, c); writeErr != nil {
		return v, writeErr
	}
	v.Version.Revision++
	return v, nil
}

// ActiveChats selects only handles and attempts requiring reconciliation.
func (s *Service) ActiveChats(ctx context.Context) (_ []string, err error) {
	const query = `SELECT owner FROM managed_conversations WHERE status IN (?,?,?)`
	rows, err := s.db.Reader.QueryContext(ctx, query, chat.Starting, chat.Working, chat.Ready)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var ids []string
	for rows.Next() {
		var id string
		if writeErr := rows.Scan(&id); writeErr != nil {
			return nil, writeErr
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
