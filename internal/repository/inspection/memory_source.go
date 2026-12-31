package inspection

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/samber/mo"

	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// managedMemoryRoots projects only registered managed chats from the canonical navigation roots.
const managedMemoryRoots = `
 SELECT n.id,n.origin_git_common_dir,n.origin_physical_cwd,coalesce(mc.title,''),n.work_stage_id,
 n.archived_at_ms IS NOT NULL,n.initialized_at_ms,coalesce(e.created_at_ms,a.created_at_ms,n.initialized_at_ms),
 o.worktree_id IS NOT NULL,coalesce(wb.path,''),wb.last_known_branch,wb.created_branch,coalesce(wb.status,'')
 FROM navigation_roots n JOIN managed_chats mc ON mc.orchestrator_id=n.id
 LEFT JOIN orchestrators o ON o.id=n.id AND n.standalone=0
 LEFT JOIN worktrees wb ON wb.id=o.worktree_id
 LEFT JOIN session_activity a ON a.cursor=(SELECT max(cursor) FROM session_activity WHERE task_id=n.id)
 LEFT JOIN session_events e ON e.session_id=a.session_id AND e.seq=a.execution_seq`

// memoryWorktree holds durable checkout provenance without filesystem observations.
type memoryWorktree struct {
	path            string                   // Canonical worktree root.
	lastKnownBranch mo.Option[string]        // Most recently observed branch.
	createdBranch   mo.Option[string]        // Branch recorded at creation, if known.
	status          workspace.WorktreeStatus // Registry lifecycle state.
}

// scanMemoryWorktree projects the provenance fields of a ready worktree.
func scanMemoryWorktree(row *sql.Rows) (memoryWorktree, error) {
	var tree memoryWorktree
	err := row.Scan(&tree.path, &tree.lastKnownBranch, &tree.createdBranch, &tree.status)
	return tree, err
}

// applyTo sets provenance when the root has a matched worktree.
func (tree memoryWorktree) applyTo(root *memory.RootEligibility) {
	if tree.path != "" {
		root.CheckoutPath = tree.path
		root.Branch = mo.EmptyableToOption(cmp.Or(tree.lastKnownBranch.OrEmpty(), tree.createdBranch.OrEmpty()))
		root.WorktreeActive = tree.status == workspace.WorktreeStatusReady
	}
}

// matchMemoryWorktree finds the most specific ready checkout containing a stored origin.
func matchMemoryWorktree(trees []memoryWorktree, dir string) memoryWorktree {
	var match memoryWorktree
	for _, tree := range trees {
		if len(tree.path) > len(match.path) && (tree.path == dir || workspace.IsStrictlyInside(dir, tree.path)) {
			match = tree
		}
	}
	return match
}

// memoryRootRow keeps explicit worktree bindings separate from inferred matches.
type memoryRootRow struct {
	root  memory.RootEligibility // Root metadata, initially anchored to the stored origin.
	bound bool                   // Whether the root has an explicit worktree binding.
	tree  memoryWorktree         // Worktree selected by the explicit binding, if present.
}

// scanMemoryRoot resolves the navigation origin with the same project identity as lifecycle operations.
func scanMemoryRoot(row *sql.Rows) (memoryRootRow, error) {
	var record memoryRootRow
	root, tree := &record.root, &record.tree
	var common, dir string
	var created, updated int64
	err := row.Scan(&root.RootID, &common, &dir, &root.Title, &root.WorkStage, &root.Archived, &created, &updated,
		&record.bound, &tree.path, &tree.lastKnownBranch, &tree.createdBranch, &tree.status)
	identity := projectid.Identity(common, dir)
	root.ProjectKey, root.ProjectName = projectid.Key(common, dir), identity.Name
	root.CreatedAt, root.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	root.CheckoutPath = dir
	return record, err
}

// memoryRoots loads project policy and checkout provenance in the same snapshot as the roots.
func (s *readSnapshot) memoryRoots(ctx context.Context, id string) ([]memory.RootEligibility, error) {
	query := `WITH ` + taskroot.NavigationCTE + managedMemoryRoots
	var args []any
	if id != "" {
		query = `WITH RECURSIVE ` + taskroot.SingleRootCTE + managedMemoryRoots
		args = append(args, id)
	}
	records, err := readCheckoutRows(ctx, s.tx, query, scanMemoryRoot, args...)
	if err != nil {
		return nil, err
	}
	type project struct {
		name     string // Current registry display name.
		excluded bool   // Durable project memory policy.
	}
	projects := make(map[string]project)
	ready := make(map[string][]memoryWorktree)
	roots := make([]memory.RootEligibility, 0, len(records))
	for i := range records {
		record := &records[i]
		root := &record.root
		p, ok := projects[root.ProjectKey]
		if !ok {
			const query = `SELECT coalesce(display_name,name),memory_excluded FROM projects WHERE key=?`
			p.name = root.ProjectName
			err = s.tx.QueryRowContext(ctx, query, root.ProjectKey).Scan(&p.name, &p.excluded)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			projects[root.ProjectKey] = p
		}
		root.ProjectName, root.MemoryExcluded = p.name, p.excluded

		// An explicit binding wins even if a different worktree now occupies that path.
		if !record.bound && root.CheckoutPath != "" {
			trees, loaded := ready[root.ProjectKey]
			if !loaded {
				const query = `SELECT path,last_known_branch,created_branch,status FROM worktrees WHERE project_key=? AND status=?`
				trees, err = readCheckoutRows(
					ctx,
					s.tx,
					query,
					scanMemoryWorktree,
					root.ProjectKey,
					workspace.WorktreeStatusReady,
				)
				if err != nil {
					return nil, err
				}
				ready[root.ProjectKey] = trees
			}
			record.tree = matchMemoryWorktree(trees, root.CheckoutPath)
		}
		record.tree.applyTo(root)
		roots = append(roots, *root)
	}
	return roots, nil
}

// rootMemoryConversation maps a root to its own conversation identity.
func rootMemoryConversation(root memory.RootEligibility) memory.Conversation {
	return memory.Conversation{
		Key:            root.RootID,
		RootID:         root.RootID,
		ParentID:       mo.None[string](),
		LocalSessionID: mo.None[string](),
		Role:           mo.None[string](),
		ProjectKey:     root.ProjectKey,
	}
}

// memoryMember carries canonical tree membership and the child's recency.
type memoryMember struct {
	conversation memory.Conversation // Canonical identity, with project filled from the root.
	updated      time.Time           // Latest session update, or creation in its absence.
}

// memoryMembership joins the registered owner to every delegated session, including direct root children.
const memoryMembership = ` FROM sessions s JOIN orchestrators o ON o.id=s.orchestrator_id
 JOIN task_owners own ON own.owner_id=o.id JOIN managed_chats mc ON mc.orchestrator_id=own.task_id`

// memoryMemberColumns are shared by identity, candidate and direct-child reads.
const memoryMemberColumns = `s.id,own.task_id,coalesce(o.parent_session_id,own.task_id),s.local_session_id,s.agent,
 coalesce(s.updated_at_ms,s.created_at_ms)`

// scan fills child identity from the durable owner relation.
func (m *memoryMember) scan(rows *sql.Rows) error {
	var ms int64
	c := &m.conversation
	err := rows.Scan(&c.Key, &c.RootID, &c.ParentID, &c.LocalSessionID, &c.Role, &ms)
	m.updated = time.UnixMilli(ms).UTC()
	return err
}

// scanMemoryMember decodes a child without reading its history or opening prompt.
func scanMemoryMember(row *sql.Rows) (memoryMember, error) {
	var member memoryMember
	err := member.scan(row)
	return member, err
}

// memoryScopeMatches restricts roots independently of current project exclusion.
func memoryScopeMatches(root memory.RootEligibility, filter memory.HistoryFilter) bool {
	if root.Archived && !filter.IncludeArchived {
		return false
	}
	switch filter.Scope {
	case policy.ScopeCurrent:
		return root.RootID == filter.RootID
	case policy.ScopeWorkspace:
		return root.ProjectKey == filter.ProjectKey
	case policy.ScopeAll:
		return true
	case policy.ScopeNone:
		return false
	}
	return false
}

// newestMemoryFirst sorts roots and descendants by recency, then by global key.
func newestMemoryFirst(a, b memoryMember) int {
	return cmp.Or(b.updated.Compare(a.updated), cmp.Compare(b.conversation.Key, a.conversation.Key))
}

// ResolveEligibleConversations returns conversations authorized by the filter.
func (s *Service) ResolveEligibleConversations(
	ctx context.Context,
	filter memory.HistoryFilter,
) (memory.EligibleConversations, error) {
	out := memory.EligibleConversations{
		Roots:                   make(map[string]memory.RootEligibility),
		Conversations:           nil,
		ExcludedProjectsOmitted: false,
	}
	if filter.Scope == policy.ScopeNone {
		return out, nil
	}
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		rootID := ""
		if filter.Scope == policy.ScopeCurrent {
			rootID = filter.RootID
		}
		roots, err := snapshot.memoryRoots(ctx, rootID)
		if err != nil {
			return err
		}
		memberships, err := snapshot.memoryGroupMemberships(ctx, filter)
		if err != nil {
			return err
		}
		members := collectEligibleMemoryRoots(roots, memberships, filter, &out)
		if filter.IncludeDelegated && len(out.Roots) != 0 {
			delegated, readErr := snapshot.eligibleMemoryChildren(ctx, rootID, out.Roots)
			if readErr != nil {
				return readErr
			}
			members = append(members, delegated...)
		}
		slices.SortFunc(members, newestMemoryFirst)
		for i := range members {
			conversation := members[i].conversation
			if key, ok := filter.ConversationKey.Get(); !ok || key == conversation.Key {
				out.Conversations = append(out.Conversations, conversation)
			}
		}
		return nil
	})
	return out, err
}

// memoryGroupMemberships loads project group memberships inside the snapshot only when group filtering is active.
func (s *readSnapshot) memoryGroupMemberships(
	ctx context.Context,
	filter memory.HistoryFilter,
) (map[string][]string, error) {
	if !filter.GroupFilter.Active() {
		return map[string][]string{}, nil
	}
	return workspacetx.LoadProjectGroupMembershipsTx(ctx, s.tx)
}

// collectEligibleMemoryRoots applies scope, group filter, and project memory exclusion to candidate roots.
func collectEligibleMemoryRoots(
	roots []memory.RootEligibility,
	memberships map[string][]string,
	filter memory.HistoryFilter,
	out *memory.EligibleConversations,
) []memoryMember {
	var members []memoryMember
	for i := range roots {
		root := roots[i]
		if !memoryScopeMatches(root, filter) {
			continue
		}
		if filter.GroupFilter.Active() && !filter.GroupFilter.Matches(memberships[root.ProjectKey]) {
			continue
		}
		if root.MemoryExcluded {
			out.ExcludedProjectsOmitted = true
			continue
		}
		out.Roots[root.RootID] = root
		members = append(members, memoryMember{
			conversation: rootMemoryConversation(root),
			updated:      root.UpdatedAt,
		})
	}
	return members
}

// eligibleMemoryChildren attaches the enclosing project's identity only to children of eligible roots.
func (s *readSnapshot) eligibleMemoryChildren(
	ctx context.Context,
	rootID string,
	roots map[string]memory.RootEligibility,
) ([]memoryMember, error) {
	const children = `SELECT ` + memoryMemberColumns + memoryMembership + ` WHERE (?1='' OR own.task_id=?1)`
	members, err := readCheckoutRows(ctx, s.tx, children, scanMemoryMember, rootID)
	if err != nil {
		return nil, err
	}
	kept := members[:0]
	for i := range members {
		member := &members[i]
		if root, ok := roots[member.conversation.RootID]; ok {
			member.conversation.ProjectKey = root.ProjectKey
			kept = append(kept, *member)
		}
	}
	return kept, nil
}

// ResolveRootEligibility reads authoritative metadata even for excluded projects.
func (s *Service) ResolveRootEligibility(ctx context.Context, id string) (mo.Option[memory.RootEligibility], error) {
	var out mo.Option[memory.RootEligibility]
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		root, err := snapshot.memoryRoot(ctx, id)
		out = root
		return err
	})
	return out, err
}

// memoryRoot resolves an exact root ID without interpreting an empty ID as a wildcard.
func (s *readSnapshot) memoryRoot(ctx context.Context, id string) (mo.Option[memory.RootEligibility], error) {
	if id == "" {
		return mo.None[memory.RootEligibility](), nil
	}
	roots, err := s.memoryRoots(ctx, id)
	if err != nil || len(roots) == 0 {
		return mo.None[memory.RootEligibility](), err
	}
	return mo.Some(roots[0]), nil
}

// ResolveConversationIdentity resolves only conversations in a managed tree.
func (s *Service) ResolveConversationIdentity(ctx context.Context, key string) (mo.Option[memory.Conversation], error) {
	var out mo.Option[memory.Conversation]
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		identity, err := snapshot.memoryIdentity(ctx, key)
		out = identity
		return err
	})
	return out, err
}

// memoryIdentity identifies a root or a delegated session and binds it to the root project.
func (s *readSnapshot) memoryIdentity(ctx context.Context, key string) (mo.Option[memory.Conversation], error) {
	root, err := s.memoryRoot(ctx, key)
	if err != nil {
		return mo.None[memory.Conversation](), err
	}
	if value, ok := root.Get(); ok {
		return mo.Some(rootMemoryConversation(value)), nil
	}
	const query = `SELECT ` + memoryMemberColumns + memoryMembership + ` WHERE s.id=?`
	members, err := readCheckoutRows(ctx, s.tx, query, scanMemoryMember, key)
	if err != nil || len(members) == 0 {
		return mo.None[memory.Conversation](), err
	}
	member := members[0].conversation
	root, err = s.memoryRoot(ctx, member.RootID)
	if err != nil || root.IsNone() {
		return mo.None[memory.Conversation](), err
	}
	member.ProjectKey = root.OrEmpty().ProjectKey
	return mo.Some(member), nil
}

// ResolveProjectCounts returns durable policy and managed chat counts.
func (s *Service) ResolveProjectCounts(ctx context.Context, key string) (memory.ProjectMemoryCounts, error) {
	var out memory.ProjectMemoryCounts
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		const policyQuery = `SELECT coalesce((SELECT memory_excluded FROM projects WHERE key=?),0)`
		if err := snapshot.tx.QueryRowContext(ctx, policyQuery, key).Scan(&out.Excluded); err != nil {
			return err
		}
		roots, err := snapshot.memoryRoots(ctx, "")
		if err != nil {
			return err
		}
		for i := range roots {
			root := &roots[i]
			if root.ProjectKey != key {
				continue
			}
			out.ChatsCount++
			if root.Archived {
				out.ArchivedChatsCount++
			}
		}
		return nil
	})
	return out, err
}

// ListDirtyCandidates maps execution notifications to affected managed conversations.
func (s *Service) ListDirtyCandidates(ctx context.Context, ids []string, fullScan bool) ([]memory.Conversation, error) {
	if fullScan {
		eligible, err := s.ResolveEligibleConversations(
			ctx,
			memory.HistoryFilter{
				Scope:            policy.ScopeAll,
				RootID:           "",
				ProjectKey:       "",
				GroupFilter:      projectgroup.Filter{},
				ConversationKey:  mo.None[string](),
				IncludeArchived:  true,
				IncludeDelegated: true,
			},
		)
		return eligible.Conversations, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	encoded, encodeErr := json.Marshal(ids)
	if encodeErr != nil {
		return nil, encodeErr
	}
	var out []memory.Conversation
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		// Child activity can add an independent settlement point to the parent's transcript.
		const query = `WITH dirty AS (SELECT value AS id FROM json_each(?)),
 candidates AS (
  SELECT id FROM dirty
  UNION SELECT parent_session_id FROM orchestrators WHERE id IN dirty
  UNION SELECT own.task_id ` + memoryMembership + ` WHERE s.id IN dirty
  UNION SELECT coalesce(o.parent_session_id,own.task_id) ` + memoryMembership + ` WHERE s.id IN dirty
  UNION SELECT task_id FROM task_owners WHERE owner_id IN dirty
 ) SELECT id FROM candidates WHERE id IS NOT NULL ORDER BY id`
		keys, err := readCheckoutRows(
			ctx,
			snapshot.tx,
			query,
			func(row *sql.Rows) (string, error) { var id string; scanErr := row.Scan(&id); return id, scanErr },
			string(encoded),
		)
		if err != nil {
			return err
		}
		roots := make(map[string]memory.RootEligibility)
		for _, key := range keys {
			identity, readErr := snapshot.memoryIdentity(ctx, key)
			if readErr != nil {
				return readErr
			}
			member, ok := identity.Get()
			if !ok {
				continue
			}
			root, ok := roots[member.RootID]
			if !ok {
				result, rootErr := snapshot.memoryRoot(ctx, member.RootID)
				if rootErr != nil {
					return rootErr
				}
				root = result.OrEmpty()
				roots[member.RootID] = root
			}
			if !root.MemoryExcluded {
				out = append(out, member)
			}
		}
		return nil
	})
	return out, err
}
