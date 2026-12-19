package registration

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// Session ID formatting and sequence-allocation SQL statements.
const (
	sessionID      = delegation.IDPrefix + "%d"
	allocateGlobal = `INSERT INTO sequences(name,last_value) VALUES('session',1)
 ON CONFLICT(name) DO UPDATE SET last_value=last_value+1 RETURNING last_value`
	allocateLocal = `UPDATE orchestrators SET last_local_seq=last_local_seq+1 WHERE id=? RETURNING last_local_seq`
)

// ReserveSessionIDs advances both sequences in the transaction that creates the session.
func ReserveSessionIDs(ctx context.Context, tx *sql.Tx, owner string) (globalID, localID string, err error) {
	var global, local int64
	if err = tx.QueryRowContext(ctx, allocateGlobal).Scan(&global); err != nil {
		return "", "", fmt.Errorf("allocate global session ID: %w", err)
	}
	if err = tx.QueryRowContext(ctx, allocateLocal, owner).Scan(&local); err != nil {
		return "", "", fmt.Errorf("allocate owner-local session ID: %w", err)
	}
	return fmt.Sprintf(sessionID, global), fmt.Sprintf(sessionID, local), nil
}
