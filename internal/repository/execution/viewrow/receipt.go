package viewrow

import (
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// ReceiptQuery is shared by independent reconciliation and transactional admission.
const ReceiptQuery = `SELECT kind,target,digest,owner,epoch,coalesce(attempt_id,0),disposition,
 coalesce(diagnostic,'') FROM managed_operations WHERE id=?`

// Receipt treats an unclaimed operation as absent, not a rejected command.
func Receipt(row *sql.Row, id string) (chat.Intent, chat.Receipt, error) {
	var i chat.Intent
	var r chat.Receipt
	err := row.Scan(&i.Kind, &i.Target, &i.Digest, &r.TaskID, &r.Epoch, &r.AttemptID, &r.Disposition, &r.Diagnostic)
	if errors.Is(err, sql.ErrNoRows) {
		return i, r, nil
	}
	i.ID = id
	r.OperationID = id
	r.Kind = i.Kind
	return i, r, err
}
