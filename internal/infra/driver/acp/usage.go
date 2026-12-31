package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// sessionUsageState tracks cumulative ACP session tokens and cost across live turn updates,
// finalized session/prompt results, and pre-bind buffering.
type sessionUsageState struct {
	// committed holds cumulative session usage finalized across prior turns and persisted resume baselines.
	committed execution.SessionUsage
	// pendingTurn holds the latest live per-turn token breakdown reported during an active turn.
	pendingTurn mo.Option[execution.SessionUsage]
	// pendingBindCost buffers pre-bind usage_update.cost snapshots keyed by candidate session ID.
	pendingBindCost map[string]execution.SessionCost
	// pendingBindTurn buffers pre-bind _meta turnUsage snapshots keyed by candidate session ID.
	pendingBindTurn map[string]execution.SessionUsage
}

// snapshot returns the current cumulative session usage combining committed totals with any live in-flight turn delta.
func (s sessionUsageState) snapshot() (execution.SessionUsage, bool) {
	out := s.committed
	if pending, hasPending := s.pendingTurn.Get(); hasPending {
		out = addSessionTokens(out, pending)
	}
	return out, out.Valid()
}

// setCost records the latest cumulative cost while preserving any accumulated token counts.
func (s *sessionUsageState) setCost(cost execution.SessionCost) {
	s.committed.Cost = mo.Some(cost)
}

// acpTokenUsage decodes the ACP token usage JSON object shared by session/prompt results
// and profile-provided usage_update _meta turnUsage payloads.
type acpTokenUsage struct {
	// InputTokens reports input tokens (non-cached on Antigravity; inclusive on some generic ACP peers).
	InputTokens mo.Option[int64] `json:"inputTokens"`
	// OutputTokens reports output tokens (including thought tokens when reported by Antigravity).
	OutputTokens mo.Option[int64] `json:"outputTokens"`
	// CachedReadTokens reports prompt-cache read tokens.
	CachedReadTokens mo.Option[int64] `json:"cachedReadTokens"`
	// CachedWriteTokens reports prompt-cache write tokens.
	CachedWriteTokens mo.Option[int64] `json:"cachedWriteTokens"`
	// ThoughtTokens reports reasoning output tokens when separated by the peer.
	ThoughtTokens mo.Option[int64] `json:"thoughtTokens"`
	// TotalTokens reports the total token count for the turn or step group.
	TotalTokens mo.Option[int64] `json:"totalTokens"`
}

// acpSessionCost decodes the optional cost object inside ACP usage_update notifications.
type acpSessionCost struct {
	// Amount reports the cumulative session cost magnitude.
	Amount mo.Option[float64] `json:"amount"`
	// Currency identifies the ISO currency code or unit label.
	Currency string `json:"currency"`
}

// observeUsage records usage_update notifications for managed and delegated sessions, buffering pre-bind reports by ID.
// Context footprint, cumulative cost, and profile _meta turnUsage decode independently;
// suppressUsage suppresses only context updates.
func (p *protocol) observeUsage(ctx context.Context, raw jsontext.Value) {
	var params struct {
		Session string `json:"sessionId"`
		Update  struct {
			Kind string           `json:"sessionUpdate"`
			Used mo.Option[int64] `json:"used"`
			Size mo.Option[int64] `json:"size"`
			Cost *acpSessionCost  `json:"cost"`
			Meta jsontext.Value   `json:"_meta"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil || params.Update.Kind != updates.KindUsageUpdate ||
		params.Session == "" || (p.sessionID != "" && params.Session != p.sessionID) {
		return
	}
	if !p.suppressUsage && params.Update.Used.IsSome() {
		p.recordContextUsage(ctx, params.Session, execution.ContextUsage{
			UsedTokens:  params.Update.Used,
			LimitTokens: params.Update.Size.OrEmpty(),
		})
	}
	changed := false
	if cost, ok := decodeACPSessionCost(params.Update.Cost); ok {
		changed = p.recordSessionCost(params.Session, cost) || changed
	}
	if delta, ok := p.decodeProfileTurnUsage(params.Update.Meta); ok {
		changed = p.recordTurnUsage(params.Session, delta) || changed
	}
	if changed {
		p.emitSessionUsage(ctx)
	}
}

// decodeACPSessionCost validates an optional ACP usage_update cost payload.
func decodeACPSessionCost(raw *acpSessionCost) (execution.SessionCost, bool) {
	if raw == nil {
		return execution.SessionCost{}, false
	}
	amount, hasAmount := raw.Amount.Get()
	if !hasAmount {
		return execution.SessionCost{}, false
	}
	cost := execution.SessionCost{
		Amount:   amount,
		Currency: raw.Currency,
	}
	return cost, cost.Valid()
}

// decodeProfileTurnUsage extracts and normalizes profile-specific live turn usage from usage_update _meta.
func (p *protocol) decodeProfileTurnUsage(meta jsontext.Value) (execution.SessionUsage, bool) {
	mp, ok := p.profile.(TurnUsageMetaProfile)
	if !ok {
		return execution.SessionUsage{}, false
	}
	return decodeACPTokenUsage(mp.ExtractTurnUsageMeta(meta))
}

// observePromptResult folds finalized session/prompt result usage into committed totals before settlement.
// When finalizePending is true (the response owns the active prompt), a present usage replaces pendingTurn
// and an absent usage commits pendingTurn as fallback; when false (secondary response while the original
// prompt stays live), only explicit usage is committed and pendingTurn remains intact for the active prompt.
func (p *protocol) observePromptResult(ctx context.Context, raw jsontext.Value, finalizePending bool) {
	delta, ok := decodePromptResultUsage(raw)
	if !ok && finalizePending {
		delta, ok = p.usage.pendingTurn.Get()
	}
	if !ok {
		return
	}
	p.usage.committed = addSessionTokens(p.usage.committed, delta)
	if finalizePending {
		p.usage.pendingTurn = mo.None[execution.SessionUsage]()
	}
	p.emitSessionUsage(ctx)
}

// decodePromptResultUsage extracts and normalizes the optional usage object from a session/prompt result.
func decodePromptResultUsage(raw jsontext.Value) (execution.SessionUsage, bool) {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return execution.SessionUsage{}, false
	}
	var res struct {
		Usage jsontext.Value `json:"usage"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return execution.SessionUsage{}, false
	}
	return decodeACPTokenUsage(res.Usage)
}

// recordContextUsage buffers or emits a validated ACP context window snapshot.
func (p *protocol) recordContextUsage(ctx context.Context, sessionID string, usage execution.ContextUsage) {
	if !usage.Valid() {
		return
	}
	if p.sessionID == "" {
		if p.pendingUsage == nil {
			p.pendingUsage = make(map[string]execution.ContextUsage)
		}
		p.pendingUsage[sessionID] = usage
		return
	}
	_ = p.emit(ctx, executionuc.NewContextUsageEvent(p.handle.request.Epoch, mo.Some(usage)))
}

// recordSessionCost buffers a pre-bind cost or updates committed session cost once bound.
func (p *protocol) recordSessionCost(sessionID string, cost execution.SessionCost) bool {
	if p.sessionID == "" {
		if p.usage.pendingBindCost == nil {
			p.usage.pendingBindCost = make(map[string]execution.SessionCost)
		}
		p.usage.pendingBindCost[sessionID] = cost
		return false
	}
	p.usage.setCost(cost)
	return true
}

// recordTurnUsage buffers a pre-bind turn delta or replaces the live in-flight turn delta once bound.
func (p *protocol) recordTurnUsage(sessionID string, delta execution.SessionUsage) bool {
	if p.sessionID == "" {
		if p.usage.pendingBindTurn == nil {
			p.usage.pendingBindTurn = make(map[string]execution.SessionUsage)
		}
		p.usage.pendingBindTurn[sessionID] = delta
		return false
	}
	p.usage.pendingTurn = mo.Some(delta)
	return true
}

// flushPendingUsage emits any pre-bind context and session usage recorded for the bound session and clears the buffers.
func (p *protocol) flushPendingUsage(ctx context.Context) {
	if usage, ok := p.pendingUsage[p.sessionID]; ok {
		_ = p.emit(ctx, executionuc.NewContextUsageEvent(p.handle.request.Epoch, mo.Some(usage)))
	}
	p.pendingUsage = nil

	changed := false
	if cost, ok := p.usage.pendingBindCost[p.sessionID]; ok {
		p.usage.setCost(cost)
		changed = true
	}
	if turn, ok := p.usage.pendingBindTurn[p.sessionID]; ok {
		p.usage.pendingTurn = mo.Some(turn)
		changed = true
	}
	p.usage.pendingBindCost = nil
	p.usage.pendingBindTurn = nil
	if changed {
		p.emitSessionUsage(ctx)
	}
}

// emitSessionUsage publishes the current cumulative session usage snapshot when valid.
func (p *protocol) emitSessionUsage(ctx context.Context) {
	if snapshot, ok := p.usage.snapshot(); ok {
		_ = p.emit(ctx, executionuc.NewSessionUsageEvent(p.handle.request.Epoch, snapshot))
	}
}

// decodeACPTokenUsage validates and normalizes an ACP token usage JSON object into a positive SessionUsage delta.
func decodeACPTokenUsage(raw jsontext.Value) (execution.SessionUsage, bool) {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return execution.SessionUsage{}, false
	}
	var payload acpTokenUsage
	if json.Unmarshal(raw, &payload) != nil || !hasPositiveACPTokenCounts(payload) {
		return execution.SessionUsage{}, false
	}

	inputTokens := normalizeACPInputTokens(payload)
	totalTokens := normalizeACPTotalTokens(payload, inputTokens)
	usage := execution.SessionUsage{
		TotalTokens:       totalTokens,
		InputTokens:       inputTokens,
		OutputTokens:      payload.OutputTokens,
		CachedInputTokens: payload.CachedReadTokens,
		Cost:              mo.None[execution.SessionCost](),
	}
	return usage, usage.Valid()
}

// hasPositiveACPTokenCounts verifies that all present token fields are non-negative and at least one is positive.
func hasPositiveACPTokenCounts(payload acpTokenUsage) bool {
	hasPositive := false
	for _, count := range []mo.Option[int64]{
		payload.InputTokens,
		payload.OutputTokens,
		payload.CachedReadTokens,
		payload.CachedWriteTokens,
		payload.ThoughtTokens,
		payload.TotalTokens,
	} {
		n, ok := count.Get()
		if !ok {
			continue
		}
		if n < 0 {
			return false
		}
		if n > 0 {
			hasPositive = true
		}
	}
	return hasPositive
}

// normalizeACPInputTokens converts peer-specific input counts into total input tokens
// including cached reads and writes.
func normalizeACPInputTokens(payload acpTokenUsage) mo.Option[int64] {
	inVal, hasIn := payload.InputTokens.Get()
	if !hasIn {
		return mo.None[int64]()
	}
	// Antigravity reports non-cached inputTokens (totalTokens = input + cachedRead + cachedWrite + output),
	// whereas some generic ACP peers include cached tokens inside inputTokens (totalTokens = input + output).
	cachedTotal := payload.CachedReadTokens.OrEmpty() + payload.CachedWriteTokens.OrEmpty()
	totalVal, hasTotal := payload.TotalTokens.Get()
	outVal, hasOut := payload.OutputTokens.Get()
	if hasTotal && hasOut && cachedTotal > 0 && inVal >= cachedTotal && inVal+outVal == totalVal {
		return mo.Some(inVal)
	}
	return mo.Some(inVal + cachedTotal)
}

// normalizeACPTotalTokens preserves a positive peer totalTokens or derives input + output when total is omitted/zero.
func normalizeACPTotalTokens(payload acpTokenUsage, inputTokens mo.Option[int64]) mo.Option[int64] {
	if tv, ok := payload.TotalTokens.Get(); ok && tv > 0 {
		return mo.Some(tv)
	}
	inVal, hasIn := inputTokens.Get()
	outVal, hasOut := payload.OutputTokens.Get()
	if hasIn && hasOut && inVal+outVal > 0 {
		return mo.Some(inVal + outVal)
	}
	return mo.None[int64]()
}

// addSessionTokens adds a positive token delta onto a cumulative baseline while preserving cost.
func addSessionTokens(base, delta execution.SessionUsage) execution.SessionUsage {
	return execution.SessionUsage{
		TotalTokens:       addOptionalTokens(base.TotalTokens, delta.TotalTokens),
		InputTokens:       addOptionalTokens(base.InputTokens, delta.InputTokens),
		OutputTokens:      addOptionalTokens(base.OutputTokens, delta.OutputTokens),
		CachedInputTokens: addOptionalTokens(base.CachedInputTokens, delta.CachedInputTokens),
		Cost:              base.Cost,
	}
}

// addOptionalTokens accumulates a present token delta onto an optional cumulative counter.
func addOptionalTokens(base, delta mo.Option[int64]) mo.Option[int64] {
	d, ok := delta.Get()
	if !ok {
		return base
	}
	return mo.Some(base.OrEmpty() + d)
}
