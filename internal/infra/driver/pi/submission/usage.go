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

// piCostCurrency is the currency unit reported by Pi session and message cost fields.
const piCostCurrency = "USD"

// refreshUsage runs only on the command worker: the reader must remain free to acknowledge the RPC.
func (t *Transport) refreshUsage(ctx context.Context) {
	const stats = "get_session_stats"
	var data struct {
		AssistantMessages int64 `json:"assistantMessages"`
		Tokens            *struct {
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
	if data.Tokens != nil || data.Cost.IsSome() {
		var input, output, cacheRead, cacheWrite, total mo.Option[int64]
		if data.Tokens != nil {
			input = data.Tokens.Input
			output = data.Tokens.Output
			cacheRead = data.Tokens.CacheRead
			cacheWrite = data.Tokens.CacheWrite
			total = data.Tokens.Total
		}
		if cumulative, ok := normalizePiSessionUsage(
			input, output, cacheRead, cacheWrite, total, data.Cost,
		); ok {
			t.replaceTotals(cumulative)
			if cumulative.Valid() && (data.AssistantMessages > 0 || hasPositiveUsage(cumulative)) {
				_ = uc.NewSessionUsageEvent(t.epoch, cumulative).Publish(ctx, t.events)
			}
		}
	}
}

// replaceTotals authoritatively replaces the cached cumulative session usage from Pi stats.
func (t *Transport) replaceTotals(usage execution.SessionUsage) {
	t.totalsMu.Lock()
	t.totals = usage
	t.totalsMu.Unlock()
}

// addMessageUsage applies a live assistant message_end usage delta onto the cumulative totals.
func (t *Transport) addMessageUsage(raw jsontext.Value) mo.Option[execution.SessionUsage] {
	var message struct {
		Role  string `json:"role"`
		Usage *struct {
			Input      mo.Option[int64] `json:"input"`
			Output     mo.Option[int64] `json:"output"`
			CacheRead  mo.Option[int64] `json:"cacheRead"`
			CacheWrite mo.Option[int64] `json:"cacheWrite"`
			Total      mo.Option[int64] `json:"totalTokens"`
			Cost       *struct {
				Total mo.Option[float64] `json:"total"`
			} `json:"cost"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &message) != nil || message.Role != framing.RoleAssistant || message.Usage == nil {
		return mo.None[execution.SessionUsage]()
	}
	cost := mo.None[float64]()
	if message.Usage.Cost != nil {
		cost = message.Usage.Cost.Total
	}
	delta, ok := normalizePiSessionUsage(
		message.Usage.Input,
		message.Usage.Output,
		message.Usage.CacheRead,
		message.Usage.CacheWrite,
		message.Usage.Total,
		cost,
	)
	if !ok || !hasPositiveUsage(delta) {
		return mo.None[execution.SessionUsage]()
	}
	t.totalsMu.Lock()
	t.totals.TotalTokens = addOptionalTokens(t.totals.TotalTokens, delta.TotalTokens)
	t.totals.InputTokens = addOptionalTokens(t.totals.InputTokens, delta.InputTokens)
	t.totals.OutputTokens = addOptionalTokens(t.totals.OutputTokens, delta.OutputTokens)
	t.totals.CachedInputTokens = addOptionalTokens(t.totals.CachedInputTokens, delta.CachedInputTokens)
	t.totals.Cost = addOptionalCost(t.totals.Cost, delta.Cost)
	snapshot := t.totals
	t.totalsMu.Unlock()
	return mo.TupleToOption(snapshot, snapshot.Valid())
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
	// Pi reports input as non-cached input tokens only; normalize InputTokens to include cacheRead and cacheWrite.
	inputTokens := mo.None[int64]()
	if input.IsSome() || cacheRead.IsSome() || cacheWrite.IsSome() {
		inputTokens = mo.Some(input.OrEmpty() + cacheRead.OrEmpty() + cacheWrite.OrEmpty())
	}
	componentSum := input.OrEmpty() + output.OrEmpty() + cacheRead.OrEmpty() + cacheWrite.OrEmpty()
	totalTokens := mo.None[int64]()
	if tv, ok := total.Get(); ok {
		if tv == 0 && componentSum > 0 {
			totalTokens = mo.Some(componentSum)
		} else {
			totalTokens = mo.Some(tv)
		}
	}
	return execution.SessionUsage{
		TotalTokens:       totalTokens,
		InputTokens:       inputTokens,
		OutputTokens:      output,
		CachedInputTokens: cacheRead,
		Cost:              sessionCost,
	}, true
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

// assistantUsage reads the final request footprint without issuing another RPC.
func assistantUsage(raw jsontext.Value, window int64) mo.Option[execution.ContextUsage] {
	var message struct {
		Reason string `json:"stopReason"`
		Role   string `json:"role"`
		Usage  struct {
			Total  mo.Option[int64] `json:"totalTokens"`
			Input  mo.Option[int64] `json:"input"`
			Output mo.Option[int64] `json:"output"`
			Read   mo.Option[int64] `json:"cacheRead"`
			Write  mo.Option[int64] `json:"cacheWrite"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &message) != nil || message.Role != framing.RoleAssistant ||
		framing.FailedAssistant(message.Reason) {
		return mo.None[execution.ContextUsage]()
	}
	u := message.Usage
	// Pi uses zero as a missing total and skips all-zero assistant reports.
	total := u.Total.OrEmpty()
	if total == 0 {
		for _, part := range []mo.Option[int64]{u.Input, u.Output, u.Read, u.Write} {
			n, ok := part.Get()
			if !ok || n < 0 {
				return mo.None[execution.ContextUsage]()
			}
			total += n
		}
	}
	usage := execution.ContextUsage{
		UsedTokens:  mo.Some(total),
		LimitTokens: window,
	}
	return mo.TupleToOption(usage, total > 0 && usage.Valid())
}
