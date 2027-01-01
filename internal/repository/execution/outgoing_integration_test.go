//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestOutgoingWriter places the accepted ordinary input and transfers a resolved Steering prefix atomically.
func TestOutgoingWriter(t *testing.T) {
	t.Parallel()
	// Arrange a starting chat backed by the real transactional writer.
	ctx := t.Context()
	db, writer := openStores(t)
	repo, reads := store.New(db, nil), inspection.New(db.Reader)
	const owner = "orch-1"
	_, err := writer.ExecContext(
		ctx,
		`UPDATE orchestrators SET physical_cwd='/project',managed_epoch=1 WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'starting');`,
	)
	require.NoError(t, err)
	send := chat.Intent{
		ID:     "send",
		Kind:   chat.Send,
		Target: owner,
		Digest: "ordinary",
	}

	parts := []chat.Image{
		{ID: "part-z", MediaType: "image/png", Size: 21, Width: 1, Height: 1},
		{ID: "part-a", MediaType: "image/png", Size: 22, Width: 2, Height: 1},
	}
	// Act by reserving an image-only starting attempt and replaying the submitted intent.
	receipt, err := repo.ChangeChat(
		ctx,
		owner,
		mo.Some(send),
		mo.None[string](),
		func(r uc.ManagedRecord) (uc.ManagedChange, error) {
			r.Messages = []chat.Message{r.State.NewMessage("", parts)}
			r.State.Version.AttemptID, r.State.Delivery = 1, execution.Preparing
			return writerChange(r), nil
		},
	)
	require.NoError(t, err)
	duplicate, err := repo.ChangeChat(ctx, owner, mo.Some(send), mo.None[string](), nil)
	// Assert the replay refers to the same committed placement and original server time before native delivery.
	require.NoError(t, err)
	require.True(t, duplicate.Replayed)
	require.Positive(t, receipt.State.Version.Revision)
	require.Zero(t, duplicate.State)
	require.Positive(t, receipt.Receipt.PlacementCursor)
	require.Equal(t, receipt.Receipt.PlacementCursor, duplicate.Receipt.PlacementCursor)
	require.Equal(t, receipt.Receipt.AcceptedAtMS, duplicate.Receipt.AcceptedAtMS)
	require.True(t, receipt.Receipt.AcceptedAtMS.IsSome())
	require.Equal(t, execution.Preparing, duplicate.Receipt.Delivery)
	// Assert the independent GET reader also returns the immutable parts in submission order.
	_, lookedUp, err := reads.ReadReceipt(ctx, send.ID)
	require.NoError(t, err)
	require.Equal(t, chat.Admitted, lookedUp.Disposition)
	require.Equal(t, parts, lookedUp.Images)

	// Arrange the original reply's acknowledgment before admitting corrections.
	change := func(decide uc.ChatDecision) {
		t.Helper()
		_, err := repo.ChangeChat(ctx, owner, mo.None[chat.Intent](), mo.None[string](), decide)
		require.NoError(t, err)
	}
	change(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		r.State.Status, r.State.Delivery = chat.Working, execution.Acknowledged
		r.State.Controls.Capabilities.Revision, r.State.Controls.Capabilities.Steer = 1, true
		return writerChange(r), nil
	})

	// Act by admitting two corrections against the same target.
	first := admitWriterCorrection(t, repo, owner, "first")
	second := admitWriterCorrection(t, repo, owner, "second")
	// Assert the second receipt's coordinates are independent of the still-admitted first head.
	require.Greater(t, second.AdmissionCursor, first.AdmissionCursor)
	_, saved, err := reads.ReadReceipt(ctx, second.OperationID)
	require.NoError(t, err)
	require.Equal(t, second.OperationID, saved.Text)
	require.Equal(t, mo.Some(int64(0)), saved.EditRevision)

	// Act by holding the non-head correction, then reusing that mutation ID against the head.
	hold := chat.Intent{
		ID:     "hold",
		Kind:   chat.SteerHold,
		Target: owner,
		Digest: "edit",
	}
	_, err = repo.ChangeChat(
		ctx,
		owner,
		mo.Some(hold.ForCorrection(second.OperationID)),
		mo.Some(second.OperationID),
		func(r uc.ManagedRecord) (uc.ManagedChange, error) {
			require.Equal(t, first.OperationID, r.HeadCorrection.MustGet().ID)
			var req chat.Request
			req.CorrectionID, req.EditOwner = second.OperationID, "editor"
			next, editErr := r.TargetCorrection.MustGet().Mutate(r.State, chat.SteerHold, req)
			c := writerChange(r)
			c.UpdatedCorrection = mo.Some(next)
			return c, editErr
		},
	)
	require.NoError(t, err)
	_, err = repo.ChangeChat(
		ctx,
		owner,
		mo.Some(hold.ForCorrection(first.OperationID)),
		mo.Some(first.OperationID),
		nil,
	)
	// Assert the mutation ID is bound to the selected correction, not the current head.
	require.ErrorIs(t, err, chat.ErrConflict)
	_, saved, err = reads.ReadReceipt(ctx, second.OperationID)
	require.NoError(t, err)
	require.Equal(t, mo.Some(int64(1)), saved.EditRevision)

	// Act by granting the first head, then retrying the grant and closing the target within an open block.
	grant := func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		c := writerChange(r)
		c.AuthorizeCorrection = first.OperationID
		return c, nil
	}
	change(grant)
	_, err = repo.ChangeChat(ctx, owner, mo.None[chat.Intent](), mo.None[string](), grant)
	require.ErrorIs(t, err, uc.ErrStaleHandle)
	change(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		r.State.ClosedToCorrections = true
		return writerChange(r), nil
	})

	// Assert the ungranted follower has an exception while the authorized first correction still awaits proof.
	_, waiting, err := reads.ReadReceipt(ctx, first.OperationID)
	require.NoError(t, err)
	require.Equal(t, chat.Admitted, waiting.Disposition)
	_, refused, err := reads.ReadReceipt(ctx, second.OperationID)
	require.NoError(t, err)
	require.Equal(t, chat.Failed, refused.Disposition)
	require.Zero(t, refused.PlacementCursor)

	// Act by confirming the first correction, then publishing the safe break twice.
	change(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		c := writerChange(r)
		c.ActionResult = chat.Done
		return c, nil
	})
	boundary := func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		c := writerChange(r)
		c.PlaceCorrections = true
		return c, nil
	}
	change(boundary)
	change(boundary)

	// Assert the posted facts are unique and ordered, even though failures resolved first.
	_, postedFirst, err := reads.ReadReceipt(ctx, first.OperationID)
	require.NoError(t, err)
	_, postedSecond, err := reads.ReadReceipt(ctx, second.OperationID)
	require.NoError(t, err)
	require.Greater(t, postedFirst.PlacementCursor, second.AdmissionCursor)
	require.Greater(t, postedSecond.PlacementCursor, postedFirst.PlacementCursor)
	require.True(t, postedSecond.EditRevision.IsNone())
	var facts int
	const posts = `SELECT count(*) FROM managed_events WHERE owner=? AND kind='steer_posted'`
	require.NoError(t, db.Reader.QueryRowContext(ctx, posts, owner).Scan(&facts))
	require.Equal(t, 2, facts)
}

// TestSteeringReadinessRevision advances the revision once when a retained correction becomes editable.
func TestSteeringReadinessRevision(t *testing.T) {
	t.Parallel()
	// Arrange recoverable preparation with a retained correction and a reopened binding.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := store.New(db, nil)
	const owner = "orch-1"
	_, err := writer.ExecContext(
		ctx,
		`UPDATE orchestrators SET physical_cwd='/project',managed_epoch=1 WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'starting');`,
	)
	require.NoError(t, err)
	update := func(decide uc.ChatDecision) {
		t.Helper()
		_, err := repo.ChangeChat(ctx, owner, mo.None[chat.Intent](), mo.None[string](), decide)
		require.NoError(t, err)
	}
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		r.Messages = []chat.Message{r.State.NewMessage("question", nil)}
		r.State.Version.AttemptID, r.State.Delivery = 1, execution.Preparing
		return writerChange(r), nil
	})
	admitWriterCorrection(t, repo, owner, "retained")
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		c := writerChange(r)
		c.Bind = "reopened-verifier"
		return c, nil
	})
	var bound uc.ManagedRecord
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		bound = r
		return uc.ManagedChange{}, nil
	})
	require.False(t, bound.HeadCorrection.MustGet().CanEdit(bound.State))

	// Act by completing readiness of the same original attempt.
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		r.State.Status = chat.Working
		return writerChange(r), nil
	})
	var ready uc.ManagedRecord
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		ready = r
		return uc.ManagedChange{}, nil
	})
	// Assert the newly actionable correction is served at a newer Steering revision.
	require.True(t, ready.HeadCorrection.MustGet().CanEdit(ready.State))
	require.True(t, ready.HeadCorrection.MustGet().CanWithdraw(ready.State))
	require.Equal(t, bound.State.Controls.SteeringRevision+1, ready.State.Controls.SteeringRevision)

	// Act by committing prose on the now-active reply.
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		r.State.Delivery = execution.Acknowledged
		c := writerChange(r)
		c.Event = execution.EventKind(execution.Text)
		c.Item.ID, c.Item.AttemptID, c.Item.Text, c.Item.Delta = "answer", r.State.Version.AttemptID, "more prose", true
		return c, nil
	})
	// Assert the prose commit does not invalidate Steering continuations.
	update(func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		require.Equal(t, ready.State.Controls.SteeringRevision, r.State.Controls.SteeringRevision)
		ready = r
		return uc.ManagedChange{}, nil
	})

	// Act by closing the target with a retained correction and claiming the successor together.
	committed, err := repo.ChangeChat(
		ctx,
		owner,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r uc.ManagedRecord) (uc.ManagedChange, error) {
			r.State.Status = chat.Ready
			r.State.ClosedToCorrections = true
			r.State.Outcome = mo.Some(execution.Completed)
			c := writerChange(r)
			c.FinishInput = chat.Done
			c.Event = execution.TurnFinished
			c.Item.AttemptID = r.State.Version.AttemptID
			r.Messages = []chat.Message{r.State.NewMessage("follow-up", nil)}
			r.State.Version.AttemptID++
			r.State.Status, r.State.Delivery = chat.Working, execution.Preparing
			r.State.ClosedToCorrections = false
			r.State.Outcome = mo.None[execution.Outcome]()
			r.Queued = true
			c.Following = mo.Some(r)
			return c, nil
		},
	)
	// Assert the returned successor has both writer increments and matches a fresh snapshot.
	require.NoError(t, err)
	require.Equal(t, ready.State.Version.AttemptID+1, committed.State.Version.AttemptID)
	require.Equal(t, ready.State.Version.Revision+1, committed.State.Version.Revision)
	require.Equal(t, ready.State.Controls.SteeringRevision+1, committed.State.Controls.SteeringRevision)
	observed, err := repo.ChangeChat(
		ctx,
		owner,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(uc.ManagedRecord) (uc.ManagedChange, error) { return uc.ManagedChange{}, nil },
	)
	require.NoError(t, err)
	require.Equal(t, observed.State.Version, committed.State.Version)
	require.Equal(t, observed.State.Controls.SteeringRevision, committed.State.Controls.SteeringRevision)
}

// TestSafeReturnWriter suppresses a whole undispatched claim while preserving its identities and the later editor.
func TestSafeReturnWriter(t *testing.T) {
	t.Parallel()
	// Arrange two available members and an edit boundary on the following member.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := store.New(db, nil)
	const owner = "orch-1"
	const setup = `UPDATE orchestrators SET physical_cwd='/project',managed_epoch=1 WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration,controls)
 VALUES ('orch-1','Review','{"EditOwner":"editor","EditItemID":3,"LastID":3}');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'ready');
 INSERT INTO managed_messages(owner,id,revision,body,pending,accepted_at_ms)
 VALUES ('orch-1',1,1,'first',1,100),('orch-1',2,1,'second',1,101),('orch-1',3,1,'held',1,102);`
	_, err := writer.ExecContext(ctx, setup)
	require.NoError(t, err)

	// Act by claiming the eligible prefix and returning it before the native write boundary.
	_, err = repo.ChangeChat(
		ctx,
		owner,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r uc.ManagedRecord) (uc.ManagedChange, error) {
			var ok bool
			r.Messages, ok = r.State.Claim(false)
			require.True(t, ok)
			require.Len(t, r.Messages, 2)
			r.State.Version.AttemptID, r.State.Status, r.State.Delivery, r.Queued = 1, chat.Working, execution.Preparing, true
			return writerChange(r), nil
		},
	)
	require.NoError(t, err)
	_, err = repo.ChangeChat(
		ctx,
		owner,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r uc.ManagedRecord) (uc.ManagedChange, error) {
			c := writerChange(r)
			c.Restored = c.Record.State.Hold(r.Messages)
			c.Record.State.Status, c.Record.State.Delivery = chat.Released, execution.Canceled
			c.Record.State.Outcome, c.Record.State.ClosedToCorrections = mo.Some(execution.Stopped), true
			c.FinishInput = branch.Stopped
			return c, nil
		},
	)
	require.NoError(t, err)

	// Assert returning the attempt does not overwrite its original claim revision.
	var claimRevision mo.Option[int64]
	const claim = `SELECT queue_revision FROM managed_attempts WHERE owner=? AND id=1`
	require.NoError(t, db.Reader.QueryRowContext(ctx, claim, owner).Scan(&claimRevision))
	require.Equal(t, mo.Some(int64(1)), claimRevision)

	// Assert the durable placements are suppressed and the Queue retains its editing identity and acceptance time.
	var suppressed, pending int
	const returned = `SELECT count(*) FROM managed_events e JOIN session_activity a ON a.managed_event=e.id
 WHERE e.owner=? AND e.kind='ordinary_posted' AND a.visibility=2`
	require.NoError(t, db.Reader.QueryRowContext(ctx, returned, owner).Scan(&suppressed))
	require.Equal(t, 2, suppressed)
	const restored = `SELECT count(*) FROM managed_messages WHERE owner=? AND pending=1 AND revision=2
 AND accepted_at_ms=99+id`
	require.NoError(t, db.Reader.QueryRowContext(ctx, restored, owner).Scan(&pending))
	require.Equal(t, 2, pending)
	var editItem int64
	const boundary = `SELECT json_extract(controls,'$.EditItemID') FROM managed_chats WHERE orchestrator_id=?`
	require.NoError(t, db.Reader.QueryRowContext(ctx, boundary, owner).Scan(&editItem))
	require.Equal(t, int64(3), editItem)

	// Assert exactly one body-free return reference, not a delivery exception or turn outcome.
	var payload string
	const liveReturn = `SELECT json_group_array(json(e.body)) FROM managed_events e
 JOIN session_activity a ON a.managed_event=e.id
 WHERE e.owner=? AND e.kind='outgoing_change' AND a.visibility=1 AND e.outcome IS NULL`
	require.NoError(t, db.Reader.QueryRowContext(ctx, liveReturn, owner).Scan(&payload))
	require.JSONEq(t, `[{"origin":"ordinary","attempt_id":1,"returned":true,"queue_revision":2}]`, payload)
}

// admitWriterCorrection supplies the result of an admission decision to the real writer.
func admitWriterCorrection(t *testing.T, repo *store.Service, owner, id string) chat.Receipt {
	t.Helper()
	intent := chat.Intent{
		ID:     id,
		Kind:   chat.Steer,
		Target: owner,
		Digest: id,
	}
	decision := func(r uc.ManagedRecord) (uc.ManagedChange, error) {
		c := writerChange(r)
		var correction chat.Correction
		correction.ID, correction.Kind, correction.Text, correction.Disposition = id, chat.Steer, id, chat.Admitted
		correction.AttemptID = r.State.Version.AttemptID
		c.NewCorrection = mo.Some(correction)
		return c, nil
	}
	receipt, err := repo.ChangeChat(t.Context(), owner, mo.Some(intent), mo.None[string](), decision)
	require.NoError(t, err)
	return receipt.Receipt
}

// writerChange initializes the writer's change contract before setting test evidence.
func writerChange(r uc.ManagedRecord) uc.ManagedChange {
	return uc.ManagedChange{
		OutputOnly:          false,
		Uploads:             nil,
		Record:              r,
		Bind:                "",
		Title:               "",
		Revoke:              false,
		Event:               "",
		Item:                chat.Item{},
		FinishOpen:          "",
		FinishInput:         "",
		Following:           mo.None[uc.ManagedRecord](),
		Pending:             mo.None[chat.Message](),
		Restored:            nil,
		Remove:              false,
		CompactionResult:    "",
		CompactionError:     "",
		ActionResult:        "",
		ActionError:         "",
		Workflow:            mo.None[workflow.Run](),
		NewCorrection:       mo.None[chat.Correction](),
		UpdatedCorrection:   mo.None[chat.Correction](),
		AuthorizeCorrection: "",
		PlaceCorrections:    false,
		ReturnedAttempt:     false,
		SaveDefault:         mo.None[uc.OrchestratorDefaultUpdate](),
		SaveCatalog:         mo.None[uc.OrchestratorCatalogUpdate](),
	}
}
