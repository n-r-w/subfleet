package viewrow

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// ReadImage looks up the original bytes and recorded MIME type within a conversation.
func ReadImage(ctx context.Context, db *sql.DB, owner, part string) (chat.ImageBlob, error) {
	const query = "SELECT content, media_type FROM managed_image_blobs WHERE owner=? AND part_id=?"
	var blob chat.ImageBlob
	err := db.QueryRowContext(ctx, query, owner, part).Scan(&blob.Data, &blob.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return chat.ImageBlob{}, chat.ErrUnknown
	}
	return blob, err
}
