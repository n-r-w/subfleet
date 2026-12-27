package memory

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Agent reads use bounded pages and a stable opaque locator prefix.
const (
	referencePrefix   = "mref_"
	managedRef        = "c:"
	delegatedRef      = "s:"
	managedIDPrefix   = "orch-"
	delegatedIDPrefix = "sf-"
)

// encodeRef produces a typed conversation locator, never an authorization grant.
func encodeRef(key string, child bool) string {
	kind := managedRef
	if child {
		kind = delegatedRef
	}
	return referencePrefix + base64.RawURLEncoding.EncodeToString([]byte(kind+key))
}

// decodeRef validates both the reference kind and canonical identifier.
func decodeRef(ref string) (key string, child, valid bool) {
	encoded, ok := strings.CutPrefix(ref, referencePrefix)
	if !ok {
		return "", false, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", false, false
	}
	switch value := string(raw); {
	case strings.HasPrefix(value, managedRef):
		key = strings.TrimPrefix(value, managedRef)
		return key, false, canonicalID(key, managedIDPrefix)
	case strings.HasPrefix(value, delegatedRef):
		key = strings.TrimPrefix(value, delegatedRef)
		return key, true, canonicalID(key, delegatedIDPrefix)
	default:
		return "", false, false
	}
}

// canonicalID accepts positive decimal sequence IDs, not user-supplied protocol tokens.
func canonicalID(value, prefix string) bool {
	digits, ok := strings.CutPrefix(value, prefix)
	if !ok || digits == "" || digits[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	return err == nil && n > 0
}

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
	if !targetAllowed(caller, root) {
		return Conversation{}, RootEligibility{}, memory.ErrScopeDenied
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
	if canonicalID(ref, delegatedIDPrefix) {
		key, err = s.directChildKey(ctx, self, ref)
		return key, mo.Some(true), err
	}
	decoded, isChild, valid := decodeRef(ref)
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
		child := &children[i].Conversation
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
	limit, err := requestLimit(req.Limit, defaultSearchLimit, maximumSearchLimit)
	if err != nil || strings.TrimSpace(req.Query) == "" {
		return mcp.ScanResponse{}, memory.ErrInvalidQuery
	}
	history, err := s.readHistory(ctx, c, Watermark{}, true)
	if err != nil {
		return mcp.ScanResponse{}, err
	}
	out := mcp.ScanResponse{
		TargetID:     encodeRef(c.Key, c.ParentID.IsSome()),
		TotalMatches: 0,
		Truncated:    false,
		Hits:         nil,
	}
	for i, turn := range readableTurns(history.turns) {
		for _, block := range turn.blocks {
			snippet, ranges := literalSnippet(block.text, req.Query)
			if len(ranges) == 0 {
				continue
			}
			out.TotalMatches++
			if len(out.Hits) < limit {
				ordinal := int64(i + 1)
				out.Hits = append(out.Hits, mcp.ScanHit{
					Turn:      ordinal,
					BlockType: block.kind,
					Timestamp: block.stamp,
					Snippet:   snippet,
					GetFrom:   ordinal,
					GetTo:     ordinal,
				})
			}
		}
	}
	out.Truncated = out.TotalMatches > len(out.Hits)
	return out, nil
}

// Sessions browses authorized recent sessions and returns independently usable child locators.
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
	limit, err := requestLimit(req.Limit, defaultSearchLimit, maximumSearchLimit)
	if err != nil || req.Offset < 0 || invalidDates(req.Since, req.Until) {
		return mcp.SessionsResponse{}, memory.ErrInvalidQuery
	}
	filter := HistoryFilter{
		Scope:            scope,
		RootID:           caller.RootID,
		ProjectKey:       caller.RootProjectKey,
		ConversationKey:  mo.None[string](),
		IncludeArchived:  req.IncludeArchived.OrElse(true),
		IncludeDelegated: false,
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
	out := mcp.SessionsResponse{
		Total:    page.Total,
		HasMore:  page.HasMore,
		Sessions: make([]mcp.SessionEntry, 0, len(page.Sessions)),
	}
	for i := range page.Sessions {
		session := &page.Sessions[i]
		children := session.Children
		if session.Root.RootID == caller.RootID && caller.ConversationKey != "" &&
			caller.ConversationKey != caller.RootID {
			children, err = s.history.ResolveDirectChildren(ctx, caller.ConversationKey)
			if err != nil {
				return mcp.SessionsResponse{}, err
			}
		}
		out.Sessions = append(out.Sessions, sessionEntry(session, children))
	}
	return out, nil
}

// sessionEntry maps current metadata and direct child authorities to agent-visible locators.
func sessionEntry(session *SessionSummary, children []ChildConversation) mcp.SessionEntry {
	r := &session.Root
	out := mcp.SessionEntry{
		TargetID:      encodeRef(r.RootID, false),
		Title:         sanitize(r.Title),
		OpeningPrompt: sanitize(session.OpeningPrompt),
		Project:       r.ProjectName,
		WorkStage:     r.WorkStage,
		Archived:      r.Archived,
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
		Turns:         session.Turns,
		Subagents:     make([]mcp.SessionChild, 0, len(children)),
	}
	for i := range children {
		child := &children[i]
		c := &child.Conversation
		out.Subagents = append(out.Subagents, mcp.SessionChild{
			Role:          c.Role.OrEmpty(),
			SessionID:     c.LocalSessionID.OrEmpty(),
			TargetID:      encodeRef(c.Key, true),
			OpeningPrompt: sanitize(child.OpeningPrompt),
			Outcome:       child.Outcome,
		})
	}
	return out
}

// invalidDates rejects an inverted inclusive date interval.
func invalidDates(since, until mo.Option[time.Time]) bool {
	return since.IsSome() && until.IsSome() && until.OrEmpty().Before(since.OrEmpty())
}

// invalidRerankIndex retains the rejected provider index in operator diagnostics.
func invalidRerankIndex(index int) error {
	return fmt.Errorf("invalid or duplicate reranker index %d", index)
}
