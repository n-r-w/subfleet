package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"reflect"
	"slices"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// ReadImage loads the original bytes just before dispatch.
func (s *Service) ReadImage(ctx context.Context, owner, part string) ([]byte, error) {
	blob, err := viewrow.ReadImage(ctx, s.db.Reader, owner, part)
	return blob.Data, err
}

// storeImages inserts uploaded image blobs and deletes blobs orphaned by pending message edits or removals.
func storeImages(ctx context.Context, tx *sql.Tx, c uc.ManagedChange, prev chat.State) error {
	const insert = "INSERT INTO managed_image_blobs(owner,part_id,content,media_type) VALUES(?,?,?,?)"
	for _, input := range c.Uploads {
		if input.Data != nil {
			if _, err := tx.ExecContext(ctx, insert, prev.ID, input.ID, input.Data, input.MediaType); err != nil {
				return err
			}
		}
	}
	item, ok := c.Pending.Get()
	if !ok {
		return nil
	}
	for _, old := range prev.Queue {
		if old.ID == item.ID {
			retained := item.Images
			if c.Remove {
				retained = nil
			}
			return deleteRemovedImages(ctx, tx, prev.ID, old.Images, retained)
		}
	}
	return nil
}

// deleteRemovedImages removes blobs no longer referenced by the pending item's manifest.
func deleteRemovedImages(ctx context.Context, tx *sql.Tx, owner string, old, retained []chat.Image) error {
	const remove = "DELETE FROM managed_image_blobs WHERE owner=? AND part_id=?"
	for _, part := range old {
		if !slices.Contains(retained, part) {
			if _, err := tx.ExecContext(ctx, remove, owner, part.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeMessage upserts a managed chat message and its image manifest.
func writeMessage(ctx context.Context, tx *sql.Tx, id string, m chat.Message, pending bool) error {
	images, err := json.Marshal(m.Images)
	if err != nil {
		return err
	}
	binding, err := json.Marshal(m.Binding)
	if err != nil {
		return err
	}
	const query = `INSERT INTO managed_messages(owner,id,revision,body,pending,images,binding) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(owner,id) DO UPDATE SET revision=excluded.revision,body=excluded.body,
 pending=excluded.pending,images=excluded.images,binding=excluded.binding`
	_, err = tx.ExecContext(ctx, query, id, m.ID, m.Revision, m.Text, pending, string(images), string(binding))
	return err
}

// storePending skips messages already written as members of a newly prepared turn.
func storePending(ctx context.Context, tx *sql.Tx, c uc.ManagedChange, v chat.State) error {
	item, ok := c.Pending.Get()
	if !ok {
		return nil
	}
	if c.Remove {
		const remove = `DELETE FROM managed_messages WHERE owner=? AND id=? AND pending=1`
		_, err := tx.ExecContext(ctx, remove, v.ID, item.ID)
		return err
	}
	if slices.ContainsFunc(v.Queue, func(m chat.Message) bool { return m.ID == item.ID }) {
		return writeMessage(ctx, tx, v.ID, item, true)
	}
	return nil
}

// storeControls persists image changes, queue mutations, action completions, and updated chat controls.
func storeControls(ctx context.Context, tx *sql.Tx, c uc.ManagedChange, prev, v chat.State) error {
	if err := storeImages(ctx, tx, c, prev); err != nil {
		return err
	}
	for _, m := range c.Restored {
		if err := writeMessage(ctx, tx, v.ID, m, true); err != nil {
			return err
		}
	}
	if err := storePending(ctx, tx, c, v); err != nil {
		return err
	}
	if reflect.DeepEqual(prev.Controls, v.Controls) {
		return nil
	}
	data, err := json.Marshal(v.Controls)
	if err != nil {
		return err
	}
	const update = `UPDATE managed_chats SET controls=? WHERE orchestrator_id=?`
	_, err = tx.ExecContext(ctx, update, string(data), v.ID)
	return err
}

// finishControlReceipts settles independent operation slots in the same writer transaction.
func finishControlReceipts(ctx context.Context, tx *sql.Tx, c uc.ManagedChange, prev chat.State) error {
	const finish = `UPDATE managed_operations SET disposition=?,diagnostic=nullif(?,'') WHERE id=? AND owner=?`
	if c.ActionResult != "" && prev.Active.OrEmpty().Kind == chat.Native {
		if _, err := tx.ExecContext(ctx, finish, c.ActionResult, c.ActionError, prev.Active.OrEmpty().ID,
			prev.ID); err != nil {
			return err
		}
	}
	if c.CompactionResult != "" {
		_, err := tx.ExecContext(ctx, finish, c.CompactionResult, c.CompactionError, prev.Compaction.OrEmpty(), prev.ID)
		return err
	}
	return nil
}
