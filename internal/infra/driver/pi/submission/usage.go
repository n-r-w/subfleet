package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// refreshUsage runs only on the command worker: the reader must remain free to acknowledge the RPC.
func (t *Transport) refreshUsage(ctx context.Context) {
	const stats = "get_session_stats"
	var data struct {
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
