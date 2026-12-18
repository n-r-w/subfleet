package viewrow

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// ReadImage looks up bytes only for a scoped browser read or native delivery.
func ReadImage(ctx context.Context, db *sql.DB, owner, part string) ([]byte, error) {
	const query = "SELECT content FROM managed_image_blobs WHERE owner=? AND part_id=?"
	var data []byte
	err := db.QueryRowContext(ctx, query, owner, part).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, chat.ErrUnknown
	}
	return data, err
}
