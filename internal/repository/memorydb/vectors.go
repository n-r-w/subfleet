package memorydb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// Vector storage uses fixed-width IEEE-754 floats and the shared indexed chunk projection.
const (
	float32Bytes  = 4
	selectVectors = `SELECT ` + chunkColumns + `, e.dims, e.vector
 FROM memory_embeddings e JOIN memory_chunks c ON c.id = e.chunk_id WHERE e.fingerprint = :fp AND `
)

// encodeVector stores each component in little-endian IEEE-754 format.
func encodeVector(vector []float32) []byte {
	blob := make([]byte, len(vector)*float32Bytes)
	for i, value := range vector {
		binary.LittleEndian.PutUint32(blob[i*float32Bytes:], math.Float32bits(value))
	}
	return blob
}

// decodeVector validates the stored dimensions before reading the BLOB.
func decodeVector(blob []byte, dims int) ([]float32, error) {
	if dims <= 0 || len(blob)%float32Bytes != 0 || len(blob)/float32Bytes != dims {
		return nil, fmt.Errorf("invalid embedding BLOB length %d for %d dimensions", len(blob), dims)
	}
	vector := make([]float32, dims)
	for i := range vector {
		vector[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[i*float32Bytes:]))
	}
	return vector, nil
}

// SaveEmbeddings stores only vectors whose target still has the content sent for embedding.
func (s *Service) SaveEmbeddings(ctx context.Context, fingerprint string, vectors []memory.ChunkEmbedding) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		// Checking the hash within the write statement also ignores chunks deleted while embedding ran.
		const query = `INSERT INTO memory_embeddings(chunk_id, fingerprint, dims, vector, created_at_ms)
 SELECT id, ?, ?, ?, ? FROM memory_chunks WHERE id = ? AND content_hash = ?
 ON CONFLICT(chunk_id) DO UPDATE SET fingerprint = excluded.fingerprint, dims = excluded.dims,
 vector = excluded.vector, created_at_ms = excluded.created_at_ms`
		now := time.Now().UnixMilli()
		for _, vector := range vectors {
			if _, err := tx.ExecContext(ctx, query, fingerprint, len(vector.Vector), encodeVector(vector.Vector), now,
				vector.ChunkID, vector.ContentHash); err != nil {
				return fmt.Errorf("save embedding for chunk %d: %w", vector.ChunkID, err)
			}
		}
		return nil
	})
}

// ScanVectors streams scoped vectors synchronously; the visitor must not call back into the index.
func (s *Service) ScanVectors(
	ctx context.Context,
	filter memory.ChunkFilter,
	fingerprint string,
	visit func(memory.VectorChunk) error,
) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := s.poolError(); err != nil {
		return err
	}
	if len(filter.ConversationKeys) == 0 {
		return ctx.Err()
	}
	args, err := scopeArgs(filter)
	if err != nil {
		return err
	}
	kinds, err := json.Marshal(selectedKinds(filter.Blocks))
	if err != nil {
		return fmt.Errorf("encode vector scan categories: %w", err)
	}
	args = append(args, sql.Named("fp", fingerprint), sql.Named("kinds", string(kinds)))
	const query = selectVectors + scopedChunks + ` AND ` + kindClause
	return s.visitVectors(ctx, visit, query, args...)
}

// LoadConversationVectors reads one conversation in turn and visible-anchor order.
func (s *Service) LoadConversationVectors(
	ctx context.Context,
	conversationKey, fingerprint string,
) ([]memory.VectorChunk, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := s.poolError(); err != nil {
		return nil, err
	}
	var vectors []memory.VectorChunk
	const query = selectVectors + ` c.conversation_key = :key ORDER BY ` + conversationOrder
	if err := s.visitVectors(ctx, func(v memory.VectorChunk) error {
		vectors = append(vectors, v)
		return nil
	}, query, sql.Named("fp", fingerprint), sql.Named("key", conversationKey)); err != nil {
		return nil, err
	}
	return vectors, nil
}

// visitVectors holds one reader cursor while forwarding decoded rows and stops at the first failure.
func (s *Service) visitVectors(
	ctx context.Context,
	visit func(memory.VectorChunk) error,
	query string,
	args ...any,
) (err error) {
	rows, err := s.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query indexed vectors: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		var dims int
		var blob []byte
		chunk, scanErr := scanChunk(rows.Scan, &dims, &blob)
		if scanErr != nil {
			return scanErr
		}
		vector, decodeErr := decodeVector(blob, dims)
		if decodeErr != nil {
			return fmt.Errorf("read vector for chunk %d: %w", chunk.ID, decodeErr)
		}
		if visitErr := visit(memory.VectorChunk{
			Chunk:  chunk,
			Vector: vector,
		}); visitErr != nil {
			return visitErr
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterate indexed vectors: %w", err)
	}
	return nil
}
