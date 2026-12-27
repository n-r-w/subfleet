package inspection

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// openingPromptRunes bounds the excerpt at a Unicode code point boundary in SQLite.
const openingPromptRunes = 240

// ListSessionsPage returns a bounded page of authorized managed chats.
func (s *Service) ListSessionsPage(ctx context.Context, query memory.SessionsQuery) (memory.SessionsPage, error) {
	var out memory.SessionsPage
	if query.Filter.Scope == policy.ScopeNone {
		return out, nil
	}
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		rootID := ""
		if query.Filter.Scope == policy.ScopeCurrent {
			rootID = query.Filter.RootID
		}
		roots, err := snapshot.memoryRoots(ctx, rootID)
		if err != nil {
			return err
		}
		roots = slices.DeleteFunc(
			roots,
			func(root memory.RootEligibility) bool { return !memorySessionMatches(root, query) },
		)
		slices.SortFunc(roots, func(a, b memory.RootEligibility) int {
			return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(b.RootID, a.RootID))
		})
		out.Total = len(roots)
		start := min(out.Total, max(0, query.Offset))
		end := start + min(out.Total-start, max(0, query.Limit))
		out.HasMore = end < out.Total
		for i := start; i < end; i++ {
			summary, readErr := snapshot.memorySessionSummary(ctx, roots[i])
			if readErr != nil {
				return readErr
			}
			out.Sessions = append(out.Sessions, summary)
		}
		return nil
	})
	return out, err
}

// memorySessionMatches selects root summaries by conversation recency, rather than passage dates.
func memorySessionMatches(root memory.RootEligibility, query memory.SessionsQuery) bool {
	if root.MemoryExcluded || !memoryScopeMatches(root, query.Filter) {
		return false
	}
	if key, ok := query.Filter.ConversationKey.Get(); ok && root.RootID != key {
		return false
	}
	if since, ok := query.Since.Get(); ok && root.UpdatedAt.Before(since) {
		return false
	}
	if until, ok := query.Until.Get(); ok && root.UpdatedAt.After(until) {
		return false
	}
	return true
}

// memorySessionSummary loads excerpts only for roots on the selected page.
func (s *readSnapshot) memorySessionSummary(
	ctx context.Context,
	root memory.RootEligibility,
) (memory.SessionSummary, error) {
	result := memory.SessionSummary{
		Root:          root,
		OpeningPrompt: "",
		Turns:         0,
		Children:      nil,
	}
	const summary = `SELECT coalesce((SELECT substr(m.body,1,?1) FROM managed_members member
 JOIN managed_messages m ON m.owner=member.owner AND m.id=member.message_id WHERE member.owner=?2
 ORDER BY member.attempt_id,member.position LIMIT 1),''),
 (SELECT count(*) FROM managed_attempts WHERE owner=?2)`
	if err := s.tx.QueryRowContext(ctx, summary, openingPromptRunes, root.RootID).
		Scan(&result.OpeningPrompt, &result.Turns); err != nil {
		return result, err
	}
	children, err := s.memoryChildren(ctx, root.RootID, root.ProjectKey)
	result.Children = children
	return result, err
}

// ResolveDirectChildren returns child summaries across all registrations of the parent.
func (s *Service) ResolveDirectChildren(ctx context.Context, id string) ([]memory.ChildConversation, error) {
	var out []memory.ChildConversation
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		parent, err := snapshot.memoryIdentity(ctx, id)
		if err != nil || parent.IsNone() {
			return err
		}
		out, err = snapshot.memoryChildren(ctx, id, parent.OrEmpty().ProjectKey)
		return err
	})
	return out, err
}

// memoryChildren keeps global identity even when two registrations share the same local ID.
func (s *readSnapshot) memoryChildren(ctx context.Context, parent, project string) ([]memory.ChildConversation, error) {
	const query = `SELECT ` + memoryMemberColumns + `,
 coalesce((SELECT substr(json_extract(x.payload_json,'$.prompt'),1,?2) FROM session_events x
 WHERE x.session_id=s.id AND x.kind='` + string(execution.TurnAccepted) + `' ORDER BY x.seq LIMIT 1),''),
 (SELECT ` + settlementOutcome + ` FROM session_events x WHERE x.session_id=s.id AND x.kind IN ` + settlementKinds + `
 ORDER BY x.seq DESC LIMIT 1)` + memoryMembership + `
 WHERE coalesce(o.parent_session_id,own.task_id)=?1 ORDER BY s.created_at_ms,s.id`
	return readCheckoutRows(ctx, s.tx, query, func(row *sql.Rows) (memory.ChildConversation, error) {
		var child memory.ChildConversation
		var member memoryMember
		err := member.scan(row, &child.OpeningPrompt, &child.Outcome)
		member.conversation.ProjectKey = project
		child.Conversation = member.conversation
		return child, err
	}, parent, openingPromptRunes)
}
