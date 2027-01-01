package memory

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Memory query hints describe common validation failures without including input values.
const (
	blankQueryHint    = "query must not be blank."
	invertedDatesHint = "until must not be earlier than since."
)

// authorizeAgent checks coarse feature access before any durable read or provider request.
func authorizeAgent(g generation, caller mcp.CallerContext) error {
	if !g.cfg.Enabled {
		return memory.ErrMemoryDisabled
	}
	if caller.RootProjectExcluded || caller.MaxScope <= memory.ScopeNone || caller.RootID == "" {
		return memory.ErrScopeDenied
	}
	return nil
}

// agentScope applies the documented default without widening the caller's grant.
func agentScope(caller mcp.CallerContext, requested mo.Option[memory.Scope]) (memory.Scope, error) {
	scope := requested.OrElse(caller.MaxScope.Clamp(memory.ScopeWorkspace))
	if scope <= memory.ScopeNone || scope > memory.ScopeAll || !caller.MaxScope.Allows(scope) {
		return memory.ScopeNone, memory.ErrScopeDenied
	}
	return scope, nil
}

// resolveTarget resolves own, direct-child, and opaque references and checks durable root policy.
func (s *Service) resolveTarget(
	ctx context.Context,
	g generation,
	caller mcp.CallerContext,
	target mo.Option[string],
) (Conversation, RootEligibility, error) {
	if err := authorizeAgent(g, caller); err != nil {
		return Conversation{}, RootEligibility{}, err
	}
	key, wantsChild, err := s.targetKey(ctx, caller, target)
	if err != nil {
		return Conversation{}, RootEligibility{}, err
	}
	c, root, err := s.referenceOwner(ctx, key, wantsChild)
	if err != nil {
		return Conversation{}, RootEligibility{}, err
	}
	if !targetAllowed(caller, root) {
		return Conversation{}, RootEligibility{}, memory.ErrScopeDenied
	}
	return c, root, nil
}

// referenceOwner checks the requested conversation kind and loads the durable root policy.
func (s *Service) referenceOwner(
	ctx context.Context,
	key string,
	wantsChild mo.Option[bool],
) (Conversation, RootEligibility, error) {
	identity, err := s.history.ResolveConversationIdentity(ctx, key)
	if err != nil {
		return Conversation{}, RootEligibility{}, err
	}
	c, ok := identity.Get()
	if !ok || wantsChild.OrElse(c.ParentID.IsSome()) != c.ParentID.IsSome() {
		return Conversation{}, RootEligibility{}, memory.ErrTargetNotFound
	}
	record, err := s.history.ResolveRootEligibility(ctx, c.RootID)
	if err != nil {
		return Conversation{}, RootEligibility{}, err
	}
	root, ok := record.Get()
	if !ok {
		return Conversation{}, RootEligibility{}, memory.ErrTargetNotFound
	}
	return c, root, nil
}

// targetKey resolves a locator to a key and, when explicit, a required conversation kind.
func (s *Service) targetKey(
	ctx context.Context,
	caller mcp.CallerContext,
	target mo.Option[string],
) (key string, child mo.Option[bool], err error) {
	self := cmp.Or(caller.ConversationKey, caller.RootID)
	ref, provided := target.Get()
	if !provided {
		return self, mo.None[bool](), nil
	}
	if memory.CanonicalDelegatedID(ref) {
		key, err = s.directChildKey(ctx, self, ref)
		return key, mo.Some(true), err
	}
	decoded, isChild, valid := memory.DecodeRef(ref)
	if !valid {
		return "", mo.None[bool](), memory.ErrTargetNotFound
	}
	return decoded, mo.Some(isChild), nil
}

// directChildKey resolves only uniquely owned local names.
func (s *Service) directChildKey(ctx context.Context, parent, local string) (string, error) {
	children, err := s.history.ResolveDirectChildren(ctx, parent)
	if err != nil {
		return "", err
	}
	var key string
	for i := range children {
		child := &children[i]
		if child.LocalSessionID.OrEmpty() != local {
			continue
		}
		if key != "" {
			return "", memory.ErrAmbiguousChildRef
		}
		key = child.Key
	}
	if key == "" {
		return "", memory.ErrTargetNotFound
	}
	return key, nil
}

// targetAllowed checks the root's live policy and the maximum scope needed to access it.
func targetAllowed(caller mcp.CallerContext, root RootEligibility) bool {
	if root.MemoryExcluded {
		return false
	}
	switch {
	case root.RootID == caller.RootID:
		return caller.MaxScope.Allows(memory.ScopeCurrent)
	case root.ProjectKey == caller.RootProjectKey:
		return caller.MaxScope.Allows(memory.ScopeWorkspace)
	default:
		return caller.MaxScope.Allows(memory.ScopeAll)
	}
}

// worktreeBranch sanitizes checkout provenance like other agent-facing root metadata.
func worktreeBranch(root RootEligibility) mo.Option[string] {
	return mo.EmptyableToOption(sanitize(root.Branch.OrEmpty()))
}

// isOtherWorktree marks only active linked worktrees with a known, different checkout.
func isOtherWorktree(root RootEligibility, callerCheckoutPath string) bool {
	return root.WorktreeActive && root.CheckoutPath != "" && callerCheckoutPath != "" &&
		root.CheckoutPath != callerCheckoutPath
}

// needsCallerCheckout reports whether a result could be in another active worktree.
func needsCallerCheckout(root RootEligibility, callerRootID string) bool {
	return root.RootID != callerRootID && root.WorktreeActive && root.CheckoutPath != ""
}

// resolveCallerCheckout reads the caller's stored checkout without changing the caller contract.
func (s *Service) resolveCallerCheckout(ctx context.Context, callerRootID string) (string, error) {
	root, err := s.history.ResolveRootEligibility(ctx, callerRootID)
	return root.OrEmpty().CheckoutPath, err
}

// otherTargetWorktree resolves the caller only when a direct target could be in another active worktree.
func (s *Service) otherTargetWorktree(ctx context.Context, root RootEligibility, callerRootID string) (bool, error) {
	if !needsCallerCheckout(root, callerRootID) {
		return false, nil
	}
	checkout, err := s.resolveCallerCheckout(ctx, callerRootID)
	return isOtherWorktree(root, checkout), err
}

// readableTurns keeps chronological source turns, excluding only unassigned session setup points.
func readableTurns(turns []historyTurn) []historyTurn {
	if len(turns) > 0 && turns[0].number == 0 {
		return turns[1:]
	}
	return turns
}

// Scan performs literal matching on durable text rather than on overlapping chunks.
func (s *Service) Scan(ctx context.Context, caller mcp.CallerContext, req mcp.ScanRequest) (mcp.ScanResponse, error) {
	c, _, err := s.resolveTarget(ctx, s.snapshot(), caller, req.TargetID)
	if err != nil {
		return mcp.ScanResponse{}, err
	}
	limit, err := requestLimit(req.Limit, subfleetmcp.ScanDefaultLimit, subfleetmcp.ScanMaxLimit)
	if err != nil || req.Offset < 0 {
		return mcp.ScanResponse{}, memory.ErrInvalidQuery
	}
	filter, err := blockFilter(req.BlockType)
	if err != nil {
		return mcp.ScanResponse{}, err
	}
	from := req.From.OrElse(1)
	if rangeErr := validateTurnBounds(from, req.To); rangeErr != nil {
		return mcp.ScanResponse{}, rangeErr
	}
	if strings.TrimSpace(req.Query) == "" {
		return mcp.ScanResponse{}, memory.NewQueryError(blankQueryHint)
	}
	history, err := s.readHistory(ctx, c, Watermark{}, true)
	if err != nil {
		return mcp.ScanResponse{}, err
	}
	out := mcp.ScanResponse{
		HasMore:      false,
		TotalMatches: 0,
		Hits:         nil,
	}
	turns := readableTurns(history.turns)
	end := min(req.To.OrElse(int64(len(turns))), int64(len(turns)))
	start := min(from-1, end)
	needle := foldText(req.Query)
	for i, turn := range turns[start:end] {
		for _, block := range turn.blocks {
			if !filter.Matches(block.kind) || !containsFolded(block.text, needle) {
				continue
			}
			out.TotalMatches++
			if out.TotalMatches > req.Offset && len(out.Hits) < limit {
				snippet, _ := literalSnippet(block.text, req.Query)
				ordinal := start + int64(i) + 1
				out.Hits = append(out.Hits, mcp.ScanHit{
					SubagentTargetID: block.child,
					Turn:             ordinal,
					BlockType:        block.kind,
					Timestamp:        block.stamp,
					Snippet:          snippet,
				})
			}
		}
	}
	out.HasMore = out.TotalMatches-req.Offset > len(out.Hits)
	return out, nil
}

// Sessions lists recently active conversations within the authorized scope.
func (s *Service) Sessions(
	ctx context.Context,
	caller mcp.CallerContext,
	req mcp.SessionsRequest,
) (mcp.SessionsResponse, error) {
	if err := authorizeAgent(s.snapshot(), caller); err != nil {
		return mcp.SessionsResponse{}, err
	}
	scope, err := agentScope(caller, req.Scope)
	if err != nil {
		return mcp.SessionsResponse{}, err
	}
	limit, err := requestLimit(req.Limit, subfleetmcp.SessionsDefaultLimit, subfleetmcp.SessionsMaxLimit)
	if err != nil || req.Offset < 0 {
		return mcp.SessionsResponse{}, memory.ErrInvalidQuery
	}
	if invalidDates(req.Since, req.Until) {
		return mcp.SessionsResponse{}, memory.NewQueryError(invertedDatesHint)
	}
	filter := HistoryFilter{
		IncludeWatermarks: false,
		Scope:             scope,
		RootID:            caller.RootID,
		ProjectKey:        caller.RootProjectKey,
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   req.IncludeArchived.OrElse(true),
		IncludeDelegated:  false,
	}
	page, err := s.history.ListSessionsPage(ctx, SessionsQuery{
		Filter: filter,
		Since:  req.Since,
		Until:  req.Until,
		Offset: req.Offset,
		Limit:  limit,
	})
	if err != nil {
		return mcp.SessionsResponse{}, err
	}
	checkout, err := s.sessionCallerCheckout(ctx, page.Sessions, caller.RootID)
	if err != nil {
		return mcp.SessionsResponse{}, err
	}
	out := mcp.SessionsResponse{
		HasMore:  page.HasMore,
		Sessions: make([]mcp.SessionEntry, 0, len(page.Sessions)),
	}
	for i := range page.Sessions {
		out.Sessions = append(out.Sessions, sessionEntry(&page.Sessions[i], scope, checkout))
	}
	return out, nil
}

// sessionCallerCheckout reuses the caller's metadata from the page before reading separately.
func (s *Service) sessionCallerCheckout(
	ctx context.Context,
	sessions []SessionSummary,
	callerRootID string,
) (string, error) {
	needed := false
	for i := range sessions {
		root := sessions[i].Root
		if root.RootID == callerRootID {
			return root.CheckoutPath, nil
		}
		needed = needed || needsCallerCheckout(root, callerRootID)
	}
	if needed {
		return s.resolveCallerCheckout(ctx, callerRootID)
	}
	return "", nil
}

// sessionEntry maps the root to a locator and uses the bounded prompt only when no title is set.
func sessionEntry(session *SessionSummary, scope memory.Scope, callerCheckoutPath string) mcp.SessionEntry {
	r := &session.Root
	title := sanitize(r.Title)
	if strings.TrimSpace(title) == "" {
		title = sanitize(session.OpeningPrompt)
	}
	return mcp.SessionEntry{
		Branch:        worktreeBranch(*r),
		OtherWorktree: isOtherWorktree(*r, callerCheckoutPath),

		TargetID:  memory.EncodeRef(r.RootID, false),
		Title:     title,
		Project:   projectForScope(scope, r.ProjectName),
		Archived:  r.Archived,
		UpdatedAt: r.UpdatedAt,
		Turns:     session.Turns,
	}
}

// projectForScope identifies the project only when results may span multiple projects.
func projectForScope(scope memory.Scope, name string) mo.Option[string] {
	return mo.TupleToOption(name, scope == memory.ScopeAll)
}

// invalidDates rejects an inverted inclusive date interval.
func invalidDates(since, until mo.Option[time.Time]) bool {
	return since.IsSome() && until.IsSome() && until.OrEmpty().Before(since.OrEmpty())
}
