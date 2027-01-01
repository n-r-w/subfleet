package memorydb

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// Posting probes read one extra ID to distinguish common terms from bounded lookups.
const (
	literalPostingCap = 5000
	literalMinPrefix  = 3
	literalPostingSQL = `SELECT rowid FROM memory_chunks_fts WHERE memory_chunks_fts MATCH :expr LIMIT :cap`
)

// ScanLiteralCandidates streams possible folded matches newest first without reentering the store.
func (s *Service) ScanLiteralCandidates(
	ctx context.Context,
	q memory.LiteralQuery,
	visit func(memory.Chunk) (bool, error),
) (err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if poolErr := s.poolError(); poolErr != nil {
		return poolErr
	}
	if len(q.Conversations) == 0 || len(selectedKinds(q.Blocks)) == 0 {
		return ctx.Err()
	}

	allowed, root, project := literalScope(q.Conversations)
	var ids string
	if root == "" {
		var empty bool
		ids, empty, err = s.literalPostings(ctx, q.Probe)
		if err != nil || empty {
			return err
		}
	}
	stmt, args := literalSQL(q, root, project, ids)
	rows, err := s.reader.QueryContext(ctx, stmt, args...)
	if err != nil {
		return fmt.Errorf("query literal candidates: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		chunk, scanErr := scanChunk(rows.Scan)
		if scanErr != nil {
			return scanErr
		}
		if !allowed[chunk.ConversationKey] {
			continue
		}
		more, visitErr := visit(chunk)
		if visitErr != nil || !more {
			return visitErr
		}
	}
	return rows.Err()
}

// literalScope finds common index bounds while collecting eligible keys for in-Go filtering.
func literalScope(conversations []memory.Conversation) (allowed map[string]bool, root, project string) {
	// Keep membership out of SQL so the planner cannot substitute conversation-order scans.
	root, project = conversations[0].RootID, conversations[0].ProjectKey
	allowed = make(map[string]bool, len(conversations))
	for _, c := range conversations {
		allowed[c.Key] = true
		if root != c.RootID {
			root = ""
		}
		if project != c.ProjectKey {
			project = ""
		}
	}

	return allowed, root, project
}

// literalPostings returns a JSON key set for selective probes only.
// An empty posting list rules out all matches; skipped or common probes require streaming.
func (s *Service) literalPostings(ctx context.Context, probe string) (keys string, empty bool, err error) {
	expr := literalFTSExpression(probe)
	if expr == "" {
		return "", false, nil
	}
	var ids []int64
	rows, err := s.reader.QueryContext(
		ctx,
		literalPostingSQL,
		sql.Named("expr", expr),
		sql.Named("cap", literalPostingCap+1),
	)
	if err != nil {
		return "", false, fmt.Errorf("query literal postings: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return "", false, fmt.Errorf("read literal posting: %w", err)
		}
		ids = append(ids, id)
	}

	if err = rows.Err(); err != nil {
		return "", false, fmt.Errorf("iterate literal postings: %w", err)
	}
	if len(ids) == 0 || len(ids) > literalPostingCap {
		return "", len(ids) == 0, ctx.Err()
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return "", false, fmt.Errorf("encode literal postings: %w", err)
	}
	return string(data), false, nil
}

// literalSQL drives selective probes from IDs and otherwise merges ordered category streams.
func literalSQL(q memory.LiteralQuery, root, project, ids string) (stmt string, args []any) {
	const (
		selectChunks = `SELECT ` + chunkColumns + ` FROM memory_chunks c `
		selectIDs    = `SELECT ` + chunkColumns + `
 FROM json_each(:ids) j CROSS JOIN memory_chunks c ON c.id = j.value WHERE `
		order = ` ORDER BY created_at_ms DESC, id DESC`
		union = ` UNION ALL `
	)
	var bounds string
	if since, ok := q.Since.Get(); ok {
		bounds += ` AND c.created_at_ms >= :since`
		args = append(args, sql.Named("since", sinceMillis(since)))
	}
	if until, ok := q.Until.Get(); ok {
		bounds += ` AND c.created_at_ms <= :until`
		args = append(args, sql.Named("until", until.UnixMilli()))
	}
	if before, ok := q.Before.Get(); ok {
		bounds += ` AND (c.created_at_ms,c.id) < (:before_ms,:before_id)`
		args = append(args, sql.Named("before_ms", before.CreatedAt.UnixMilli()), sql.Named("before_id", before.ID))
	}
	if pattern := literalLikePattern(q.Probe); pattern != "" {
		bounds += ` AND c.text LIKE :pattern ESCAPE '\'`
		args = append(args, sql.Named("pattern", pattern))
	}
	selected := selectedKinds(q.Blocks)
	params := make([]string, 0, len(selected))
	for i, kind := range selected {
		name := "kind" + strconv.Itoa(i)
		params = append(params, ":"+name)
		args = append(args, sql.Named(name, string(kind)))
	}
	kinds := `c.block_kind IN (` + strings.Join(params, ",") + `)`
	if ids != "" {
		return selectIDs + kinds + bounds + ` ORDER BY c.created_at_ms DESC, c.id DESC`, append(
			args,
			sql.Named("ids", ids),
		)
	}
	if root != "" {
		// Unary plus disqualifies competing indexes without changing the text comparisons.
		if len(q.Conversations) == 1 {
			bounds += ` AND +c.conversation_key = :only_key`
			args = append(args, sql.Named("only_key", q.Conversations[0].Key))
		}
		return selectChunks + `WHERE c.root_task_id = :root AND +` + kinds + bounds + order, append(
			args,
			sql.Named("root", root),
		)
	}
	prefix := selectChunks + "WHERE "
	if project != "" {
		// With time bounds SQLite may otherwise prefer a global category range.
		prefix = selectChunks + `INDEXED BY memory_chunks_project_kind_recency WHERE c.project_key = :project AND `
		args = append(args, sql.Named("project", project))
	}
	arms := make([]string, 0, len(params))
	for _, param := range params {
		arms = append(arms, prefix+`c.block_kind = `+param+bounds)
	}
	return strings.Join(arms, union) + order, args
}

// asciiAlnum identifies the ASCII word characters in unicode61.
func asciiAlnum(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

// verifiedLetter limits non-ASCII tokens to the supported Latin and Cyrillic ranges.
func verifiedLetter(r rune) bool {
	return (r >= 0xc0 && r <= 0x17f || r >= 0x400 && r <= 0x4ff) && unicode.IsLetter(r)
}

// literalFTSExpression requires only tokens with a known left boundary and verified unicode61 letters.
func literalFTSExpression(probe string) string {
	var terms []string
	seen := make(map[string]bool)
	start := -1
	for i, r := range probe {
		asciiWord := asciiAlnum(r)
		if r > 0 && r < utf8.RuneSelf && !asciiWord {
			if start >= 0 && start < i {
				token := probe[start:i]
				if !seen[token] {
					terms = append(terms, `"`+token+`"`)
					seen[token] = true
				}
			}
			start = i + 1
			continue
		}
		// An uncertain rune invalidates the entire span until the next trusted separator.
		if !asciiWord && !verifiedLetter(r) {
			start = -1
		}
	}
	if start >= 0 && start < len(probe) {
		token := probe[start:]
		if !seen[token] && (len(terms) > 0 || utf8.RuneCountInString(token) >= literalMinPrefix) {
			terms = append(terms, `"`+token+`"*`)
		}
	}
	return strings.Join(terms, " ")
}

// literalLikePattern loosens folds outside SQLite's ASCII matching, including Kelvin and long s.
func literalLikePattern(probe string) string {
	var pattern strings.Builder
	pattern.WriteByte('%')
	literal := false
	for _, r := range probe {
		switch r {
		case 0:
			return ""
		case 'k', 'K', 's', 'S':
			pattern.WriteByte('_')
			continue
		case '%', '_', '\\':
			pattern.WriteByte('\\')
		default:
			if r >= utf8.RuneSelf && unicode.SimpleFold(r) != r {
				pattern.WriteByte('_')
				continue
			}
		}
		literal = true
		pattern.WriteRune(r)
	}
	if !literal {
		return ""
	}
	pattern.WriteByte('%')
	return pattern.String()
}
