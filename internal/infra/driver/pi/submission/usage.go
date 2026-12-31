package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"math"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Pi telemetry unit, billable role, and billable entry type names.
const (
	piCostCurrency         = "USD"
	roleToolResult         = "toolResult"
	entryTypeUsage         = "usage"
	entryTypeBranchSummary = "branch_summary"
	entryTypeCompaction    = "compaction"
)

// piUsage models Pi's structured token and cost object shared across messages, compactions, and session entries.
type piUsage struct {
	Input      mo.Option[int64] `json:"input"`       // Non-cached input tokens reported by Pi.
	Output     mo.Option[int64] `json:"output"`      // Output tokens reported by Pi.
	CacheRead  mo.Option[int64] `json:"cacheRead"`   // Prompt-cache read tokens reported by Pi.
	CacheWrite mo.Option[int64] `json:"cacheWrite"`  // Prompt-cache write tokens reported by Pi.
	Total      mo.Option[int64] `json:"totalTokens"` // Provider-reported total token count.
	Cost       struct {
		Total mo.Option[float64] `json:"total"` // Total USD spend for the event.
	} `json:"cost"` // Nested cost breakdown when reported by Pi.
}

// completeComponentSum sums all four token parts only when every part is present and non-negative.
func completeComponentSum(input, output, cacheRead, cacheWrite mo.Option[int64]) (int64, bool) {
	var sum int64
	for _, part := range []mo.Option[int64]{input, output, cacheRead, cacheWrite} {
		n, ok := part.Get()
		if !ok || n < 0 {
			return 0, false
		}
		sum += n
	}
	return sum, true
}

// contextUsage derives a context window footprint from an assistant piUsage snapshot.
func (u piUsage) contextUsage(window int64) mo.Option[execution.ContextUsage] {
	// Pi uses zero as a missing total and skips all-zero assistant reports.
	total := u.Total.OrEmpty()
	if total == 0 {
		sum, ok := completeComponentSum(u.Input, u.Output, u.CacheRead, u.CacheWrite)
		if !ok {
			return mo.None[execution.ContextUsage]()
		}
		total = sum
	}
	usage := execution.ContextUsage{
		UsedTokens:  mo.Some(total),
		LimitTokens: window,
	}
	return mo.TupleToOption(usage, total > 0 && usage.Valid())
}

// sessionUsage normalizes a piUsage payload into a positive cumulative delta.
func (u piUsage) sessionUsage() mo.Option[execution.SessionUsage] {
	delta, ok := normalizePiSessionUsage(u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Total, u.Cost.Total)
	return mo.TupleToOption(delta, ok && hasPositiveUsage(delta))
}

// refreshUsage runs only on the command worker: the reader must remain free to acknowledge the RPC.
func (t *Transport) refreshUsage(ctx context.Context) {
	const stats = "get_session_stats"
	var data struct {
		AssistantMessages int64 `json:"assistantMessages"`
		Tokens            struct {
			Input      mo.Option[int64] `json:"input"`
			Output     mo.Option[int64] `json:"output"`
			CacheRead  mo.Option[int64] `json:"cacheRead"`
			CacheWrite mo.Option[int64] `json:"cacheWrite"`
			Total      mo.Option[int64] `json:"total"`
		} `json:"tokens"`
		Cost  mo.Option[float64] `json:"cost"`
		Usage struct {
			Tokens jsontext.Value `json:"tokens"`
			Window int64          `json:"contextWindow"`
		} `json:"contextUsage"`
	}
	// Optional telemetry must not consume the full command timeout on an unresponsive peer.
	query, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := t.query(query, stats, &data); err != nil {
		slog.DebugContext(ctx, "Pi session statistics unavailable", "error", err)
		return
	}
	if data.Usage.Window > 0 {
		t.window.Store(data.Usage.Window)
	}
	snapshot, reported := sessionUsage(data.Usage.Tokens, data.Usage.Window)
	if reported {
		_ = uc.NewContextUsageEvent(t.epoch, snapshot).Publish(ctx, t.events)
	}
	if cumulative, ok := normalizePiSessionUsage(
		data.Tokens.Input,
		data.Tokens.Output,
		data.Tokens.CacheRead,
		data.Tokens.CacheWrite,
		data.Tokens.Total,
		data.Cost,
	); ok && cumulative.Valid() {
		// Record any reported baseline (including all-zero fresh sessions), but publish only after activity.
		t.replaceTotals(cumulative)
		if data.AssistantMessages > 0 || hasPositiveUsage(cumulative) {
			_ = uc.NewSessionUsageEvent(t.epoch, cumulative).Publish(ctx, t.events)
		}
	}
}

// hasUsageBaseline reports whether the transport holds an established starting point for cumulative deltas.
func (t *Transport) hasUsageBaseline() bool {
	t.totalsMu.Lock()
	known := t.baselineKnown
	t.totalsMu.Unlock()
	return known
}

// replaceTotals authoritatively replaces the cached cumulative session usage from Pi stats.
func (t *Transport) replaceTotals(usage execution.SessionUsage) {
	t.totalsMu.Lock()
	t.totals = usage
	t.baselineKnown = true
	t.totalsMu.Unlock()
}

// applyUsageDelta accumulates a positive usage delta onto known totals, withholding ungrounded resumed deltas.
func (t *Transport) applyUsageDelta(delta execution.SessionUsage) mo.Option[execution.SessionUsage] {
	t.totalsMu.Lock()
	if !t.baselineKnown {
		t.totalsMu.Unlock()
		return mo.None[execution.SessionUsage]()
	}
	t.totals.TotalTokens = addOptionalTokens(t.totals.TotalTokens, delta.TotalTokens)
	t.totals.InputTokens = addOptionalTokens(t.totals.InputTokens, delta.InputTokens)
	t.totals.OutputTokens = addOptionalTokens(t.totals.OutputTokens, delta.OutputTokens)
	t.totals.CachedInputTokens = addOptionalTokens(t.totals.CachedInputTokens, delta.CachedInputTokens)
	t.totals.Cost = addOptionalCost(t.totals.Cost, delta.Cost)
	snapshot := t.totals
	t.totalsMu.Unlock()
	return mo.TupleToOption(snapshot, snapshot.Valid())
}

// decodeMessageUsage decodes a message_end payload once for both assistant context footprint and cumulative usage.
func decodeMessageUsage(
	raw jsontext.Value, window int64,
) (contextUsage mo.Option[execution.ContextUsage], sessionDelta mo.Option[execution.SessionUsage]) {
	var message struct {
		Role       string  `json:"role"`
		StopReason string  `json:"stopReason"`
		Usage      piUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &message) != nil {
		return mo.None[execution.ContextUsage](), mo.None[execution.SessionUsage]()
	}
	switch message.Role {
	case framing.RoleAssistant:
		if !framing.FailedAssistant(message.StopReason) {
			contextUsage = message.Usage.contextUsage(window)
		}
		return contextUsage, message.Usage.sessionUsage()
	case roleToolResult:
		return mo.None[execution.ContextUsage](), message.Usage.sessionUsage()
	default:
		return mo.None[execution.ContextUsage](), mo.None[execution.SessionUsage]()
	}
}

// decodeCompactionUsage extracts a positive cumulative usage delta from a committed compaction_end result object.
func decodeCompactionUsage(raw jsontext.Value) mo.Option[execution.SessionUsage] {
	var result struct {
		Usage piUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return mo.None[execution.SessionUsage]()
	}
	return result.Usage.sessionUsage()
}

// decodeEntryUsage extracts a positive cumulative usage delta from billable Pi entry_appended records.
func decodeEntryUsage(raw jsontext.Value) mo.Option[execution.SessionUsage] {
	var entry struct {
		Type  string  `json:"type"`
		Usage piUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &entry) != nil {
		return mo.None[execution.SessionUsage]()
	}
	switch entry.Type {
	case entryTypeUsage, entryTypeBranchSummary, entryTypeCompaction:
		return entry.Usage.sessionUsage()
	default:
		return mo.None[execution.SessionUsage]()
	}
}

// normalizePiSessionUsage converts Pi's non-cached input semantics and USD cost into domain SessionUsage.
func normalizePiSessionUsage(
	input, output, cacheRead, cacheWrite, total mo.Option[int64],
	cost mo.Option[float64],
) (execution.SessionUsage, bool) {
	for _, count := range []mo.Option[int64]{input, output, cacheRead, cacheWrite, total} {
		if n, ok := count.Get(); ok && n < 0 {
			return execution.SessionUsage{}, false
		}
	}
	sessionCost := mo.None[execution.SessionCost]()
	if amount, ok := cost.Get(); ok {
		if math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
			return execution.SessionUsage{}, false
		}
		// Pi defaults cost to 0 for unpriced, local, or subscription models; emit USD spend only when positive.
		if amount > 0 {
			sessionCost = mo.Some(execution.SessionCost{
				Amount:   amount,
				Currency: piCostCurrency,
			})
		}
	}
	// Pi reports input as non-cached input tokens only; normalize InputTokens only when input is present so
	// cacheRead-only payloads do not invent a denominator and fabricated 100% cache hit rate.
	inputTokens := mo.None[int64]()
	if inVal, ok := input.Get(); ok {
		inputTokens = mo.Some(inVal + cacheRead.OrEmpty() + cacheWrite.OrEmpty())
	}
	totalTokens := normalizeTotalTokens(input, output, cacheRead, cacheWrite, total)
	return execution.SessionUsage{
		TotalTokens:       totalTokens,
		InputTokens:       inputTokens,
		OutputTokens:      output,
		CachedInputTokens: cacheRead,
		Cost:              sessionCost,
	}, true
}

// normalizeTotalTokens preserves an explicit total and falls back from zero only when all four parts are present.
func normalizeTotalTokens(input, output, cacheRead, cacheWrite, total mo.Option[int64]) mo.Option[int64] {
	tv, ok := total.Get()
	if !ok {
		return mo.None[int64]()
	}
	if tv == 0 {
		if sum, complete := completeComponentSum(input, output, cacheRead, cacheWrite); complete && sum > 0 {
			return mo.Some(sum)
		}
	}
	return mo.Some(tv)
}

// hasPositiveUsage reports whether any normalized token count or cost is positive.
func hasPositiveUsage(u execution.SessionUsage) bool {
	return u.TotalTokens.OrEmpty() > 0 || u.InputTokens.OrEmpty() > 0 ||
		u.OutputTokens.OrEmpty() > 0 || u.CachedInputTokens.OrEmpty() > 0 || u.Cost.IsSome()
}

// addOptionalTokens accumulates a present delta onto an optional cumulative token counter.
func addOptionalTokens(base, delta mo.Option[int64]) mo.Option[int64] {
	d, ok := delta.Get()
	if !ok {
		return base
	}
	return mo.Some(base.OrEmpty() + d)
}

// addOptionalCost accumulates a present positive USD cost delta onto an optional cumulative session cost.
func addOptionalCost(base, delta mo.Option[execution.SessionCost]) mo.Option[execution.SessionCost] {
	d, ok := delta.Get()
	if !ok {
		return base
	}
	if b, hasBase := base.Get(); hasBase {
		return mo.Some(execution.SessionCost{
			Amount:   b.Amount + d.Amount,
			Currency: d.Currency,
		})
	}
	return mo.Some(d)
}

// sessionUsage distinguishes post-compaction null from a missing report.
func sessionUsage(tokens jsontext.Value, window int64) (mo.Option[execution.ContextUsage], bool) {
	if tokens.Kind() == jsontext.KindNull {
		return mo.None[execution.ContextUsage](), true
	}
	var used int64
	if json.Unmarshal(tokens, &used) != nil {
		return mo.None[execution.ContextUsage](), false
	}
	u := execution.ContextUsage{
		UsedTokens:  mo.Some(used),
		LimitTokens: window,
	}
	if !u.Valid() {
		return mo.None[execution.ContextUsage](), false
	}
	return mo.Some(u), true
}
