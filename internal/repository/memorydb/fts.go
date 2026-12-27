package memorydb

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// ftsOr is the only operator supplied by the adapter, combining literal alternatives.
const ftsOr = " OR "

// quoteFTSTerms escapes FTS5 syntax and removes empty, punctuation-only and duplicate terms.
func quoteFTSTerms(terms []string) []string {
	literals := make([]string, 0, len(terms))
	for _, term := range terms {
		// unicode61 indexes letters, numbers, and private-use characters by default.
		if !strings.ContainsFunc(term, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Co, r)
		}) {
			continue
		}
		literal := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		duplicate := false
		for _, previous := range literals {
			if strings.EqualFold(previous, literal) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			literals = append(literals, literal)
		}
	}
	return literals
}

// SearchFTS merges separately bounded prose and tool pools in one read snapshot.
func (s *Service) SearchFTS(ctx context.Context, query memory.FTSQuery) (_ []memory.LexicalMatch, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if poolErr := s.poolError(); poolErr != nil {
		return nil, poolErr
	}
	terms := quoteFTSTerms(query.Terms)
	if len(terms) == 0 || len(query.Filter.ConversationKeys) == 0 {
		return []memory.LexicalMatch{}, nil
	}
	args, err := scopeArgs(query.Filter)
	if err != nil {
		return nil, err
	}
	// An explicit filter receives the full first-pool quota and disables the second pool.
	kinds, tools, toolLimit := proseKinds(), toolKinds(), query.ToolLimit
	if query.Filter.Blocks != domain.BlockFilterAll {
		kinds, tools, toolLimit = selectedKinds(query.Filter.Blocks), nil, 0
	}
	proseJSON, err := json.Marshal(kinds)
	if err != nil {
		return nil, fmt.Errorf("encode lexical pool categories: %w", err)
	}
	toolJSON, err := json.Marshal(tools)
	if err != nil {
		return nil, fmt.Errorf("encode lexical tool categories: %w", err)
	}
	args = append(args, sql.Named("expression", strings.Join(terms, ftsOr)),
		sql.Named("prose", string(proseJSON)), sql.Named("tools", string(toolJSON)),
		sql.Named("prose_limit", max(query.ProseLimit, 0)), sql.Named("tool_limit", max(toolLimit, 0)))
	const selectPool = `SELECT c.id, bm25(memory_chunks_fts) AS score
 FROM memory_chunks_fts JOIN memory_chunks c ON c.id = memory_chunks_fts.rowid
 WHERE memory_chunks_fts MATCH :expression AND ` + scopedChunks + ` AND c.block_kind IN (SELECT value FROM json_each(`
	const candidateCTE = `WITH prose AS MATERIALIZED (` + selectPool + `:prose)) ORDER BY score, c.id LIMIT :prose_limit),
 tools AS MATERIALIZED (` + selectPool + `:tools)) ORDER BY score, c.id LIMIT :tool_limit),
 candidates AS (SELECT * FROM prose UNION ALL SELECT * FROM tools)`
	// Skip correlated per-term probes when a single term already guarantees MatchedTerms == 1.
	statement := candidateCTE + ` SELECT ` + chunkColumns + `, 1
 FROM candidates hit JOIN memory_chunks c ON c.id = hit.id ORDER BY hit.score, c.id`
	if len(terms) > 1 {
		termsJSON, marshalErr := json.Marshal(terms)
		if marshalErr != nil {
			return nil, fmt.Errorf("encode literal lexical terms: %w", marshalErr)
		}
		args = append(args, sql.Named("terms", string(termsJSON)))
		statement = candidateCTE + ` SELECT ` + chunkColumns + `, (SELECT count(*) FROM json_each(:terms) term
 WHERE EXISTS (SELECT 1 FROM memory_chunks_fts WHERE memory_chunks_fts MATCH term.value AND rowid = c.id))
 FROM candidates hit JOIN memory_chunks c ON c.id = hit.id ORDER BY hit.score, c.id`
	}
	rows, err := s.reader.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("search indexed passages: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	matches := []memory.LexicalMatch{}
	for rows.Next() {
		var matched int
		c, scanErr := scanChunk(rows.Scan, &matched)
		if scanErr != nil {
			return nil, scanErr
		}
		matches = append(matches, memory.LexicalMatch{
			Chunk:        c,
			MatchedTerms: matched,
		})
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate indexed lexical hits: %w", err)
	}
	return matches, nil
}
