package session

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Codex thread settings and model discovery RPC method names.
const (
	usageUpdated    = "thread/tokenUsage/updated"
	settingsUpdated = "thread/settings/updated"
	updateSettings  = "thread/settings/update"
	listModels      = "model/list"
)

// sessionControls tracks discovered capabilities and effective selection for one thread.
type sessionControls struct {
	// thread is the acquired native Codex thread identifier.
	thread string
	// epoch identifies the handle generation attached to emitted capability events.
	epoch uint64
	// events is the outbound driver event stream receiving capability updates.
	events chan<- uc.DriverEvent
	// caps holds the latest discovered models, limits, revision, and effective selection.
	caps chat.Capabilities
}

// qualify checks the acquired thread policy, bound MCP tools, and model capabilities.
func (t *Transport) qualify(
	ctx context.Context,
	id string,
	raw jsontext.Value,
	req uc.LaunchRequest,
	plan launch.Plan,
	events chan<- uc.DriverEvent,
) error {
	// Codex materializes a fresh rollout only on user input, not thread/start.
	if err := checkThread(raw, req.PhysicalCWD, plan.Model, plan.Effort); err != nil {
		return err
	}
	if err := t.checkTools(ctx, id, plan.Bridge.OrEmpty()); err != nil {
		return err
	}
	return t.discover(ctx, id, raw, req.Epoch, events, plan)
}

// discover fetches available models, reads image support, and publishes initial capabilities.
func (t *Transport) discover(
	ctx context.Context,
	id string,
	thread jsontext.Value,
	epoch uint64,
	events chan<- uc.DriverEvent,
	plan launch.Plan,
) error {
	var initial struct {
		Model    string `json:"model"`
		Effort   string `json:"reasoningEffort"`
		Provider string `json:"modelProvider"`
	}
	if err := json.Unmarshal(thread, &initial); err != nil {
		return err
	}
	models, imageLimits, err := t.models(ctx, initial.Provider)
	if err != nil {
		rpc, native := errors.AsType[framing.RPCError](err)
		if !native {
			return err
		}
		if *rpc.Code != framing.MethodNotFound {
			const warning, diagnostic = "Codex model discovery failed", "error"
			slog.WarnContext(ctx, warning, diagnostic, modelDiagnostic(err, plan))
		}
	}
	caps := chat.Capabilities{
		Compact:         true,
		Images:          imageLimits,
		SteerImages:     true,
		Revision:        1,
		Models:          models,
		Effective:       mo.None[chat.Selection](),
		Steer:           true,
		Commands:        nil,
		CommandsPending: false,
	}
	if initial.Model != "" {
		caps.Effective = mo.Some(chat.Selection{
			Model:    initial.Model,
			Thinking: initial.Effort,
		})
	}
	t.controls = sessionControls{
		thread: id,
		epoch:  epoch,
		events: events,
		caps:   caps,
	}
	if bindErr := t.BindUsage(ctx, id, epoch); bindErr != nil {
		return bindErr
	}
	return t.controls.publish(ctx)
}

// BindUsage associates usage observation with a native thread and flushes any buffered snapshots.
func (t *Transport) BindUsage(ctx context.Context, threadID string, epoch uint64) error {
	t.usageThread = threadID
	t.usageEpoch = epoch
	contextUsage, hasContext := t.pendingUsage[threadID]
	sessionUsage, hasSession := t.pendingSessionUsage[threadID]
	t.pendingUsage = nil
	t.pendingSessionUsage = nil
	if t.OnUsage == nil {
		return nil
	}
	if hasContext {
		if err := t.OnUsage(ctx, uc.NewContextUsageEvent(epoch, mo.Some(contextUsage))); err != nil {
			return err
		}
	}
	if hasSession {
		if err := t.OnUsage(ctx, uc.NewSessionUsageEvent(epoch, sessionUsage)); err != nil {
			return err
		}
	}
	return nil
}

// tokenUsageBreakdown mirrors Codex's TokenUsageBreakdown wire fields for both last and cumulative snapshots.
type tokenUsageBreakdown struct {
	TotalTokens           mo.Option[int64] `json:"totalTokens"`           // Total tokens reported for the breakdown.
	InputTokens           mo.Option[int64] `json:"inputTokens"`           // Input tokens, including cached input.
	CachedInputTokens     mo.Option[int64] `json:"cachedInputTokens"`     // Cached input tokens counted within input.
	OutputTokens          mo.Option[int64] `json:"outputTokens"`          // Generated output tokens.
	ReasoningOutputTokens mo.Option[int64] `json:"reasoningOutputTokens"` // Reasoning tokens within output.
}

// hasZeroComponents reports whether every non-total component counter is zero or omitted.
func (b tokenUsageBreakdown) hasZeroComponents() bool {
	return b.InputTokens.OrEmpty() == 0 &&
		b.CachedInputTokens.OrEmpty() == 0 &&
		b.OutputTokens.OrEmpty() == 0 &&
		b.ReasoningOutputTokens.OrEmpty() == 0
}

// isCodexOverflowSentinel reports whether a tokenUsage payload matches Codex's set_total_tokens_full
// context-overflow marker rather than a real usage measurement.
func isCodexOverflowSentinel(window mo.Option[int64], last, total tokenUsageBreakdown) bool {
	limit, hasWindow := window.Get()
	if !hasWindow || limit <= 0 {
		return false
	}
	totalTokens, hasTotal := total.TotalTokens.Get()
	lastTokens, hasLast := last.TotalTokens.Get()
	return hasTotal && totalTokens == limit && total.hasZeroComponents() &&
		hasLast && lastTokens == 0 && last.hasZeroComponents()
}

// observeUsage decodes context window and cumulative thread totals independently for the bound thread.
func (t *Transport) observeUsage(ctx context.Context, raw jsontext.Value) error {
	var params struct {
		Thread string `json:"threadId"`
		Usage  struct {
			Last   tokenUsageBreakdown `json:"last"`
			Total  tokenUsageBreakdown `json:"total"`
			Window mo.Option[int64]    `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		slog.DebugContext(ctx, "Ignoring malformed Codex token usage", "error", err)
		return nil
	}
	if params.Thread == "" || (t.usageThread != "" && params.Thread != t.usageThread) {
		return nil
	}
	// Codex signals context exhaustion by resetting last to zero and setting total.totalTokens to the window
	// with zero component counters; drop it before buffering or emitting to preserve real history.
	if isCodexOverflowSentinel(params.Usage.Window, params.Usage.Last, params.Usage.Total) {
		return nil
	}
	if params.Usage.Last.TotalTokens.IsSome() {
		contextUsage := execution.ContextUsage{
			UsedTokens:  params.Usage.Last.TotalTokens,
			LimitTokens: params.Usage.Window.OrEmpty(),
		}
		if err := t.recordContextUsage(ctx, params.Thread, contextUsage); err != nil {
			return err
		}
	}
	// In Codex TokenUsageBreakdown, inputTokens already includes cachedInputTokens.
	sessionUsage := execution.SessionUsage{
		TotalTokens:       params.Usage.Total.TotalTokens,
		InputTokens:       params.Usage.Total.InputTokens,
		OutputTokens:      params.Usage.Total.OutputTokens,
		CachedInputTokens: params.Usage.Total.CachedInputTokens,
		Cost:              mo.None[execution.SessionCost](),
	}
	return t.recordSessionUsage(ctx, params.Thread, sessionUsage)
}

// recordContextUsage buffers or emits a validated Codex context footprint snapshot.
func (t *Transport) recordContextUsage(ctx context.Context, threadID string, usage execution.ContextUsage) error {
	if !usage.Valid() {
		return nil
	}
	if t.usageThread == "" {
		if t.pendingUsage == nil {
			t.pendingUsage = make(map[string]execution.ContextUsage)
		}
		t.pendingUsage[threadID] = usage
		return nil
	}
	return t.OnUsage(ctx, uc.NewContextUsageEvent(t.usageEpoch, mo.Some(usage)))
}

// recordSessionUsage buffers or emits a validated Codex cumulative thread usage snapshot.
func (t *Transport) recordSessionUsage(ctx context.Context, threadID string, usage execution.SessionUsage) error {
	if !usage.Valid() {
		return nil
	}
	if t.usageThread == "" {
		if t.pendingSessionUsage == nil {
			t.pendingSessionUsage = make(map[string]execution.SessionUsage)
		}
		t.pendingSessionUsage[threadID] = usage
		return nil
	}
	return t.OnUsage(ctx, uc.NewSessionUsageEvent(t.usageEpoch, usage))
}

// Catalog failures can echo credentials in the gateway message or JSON error data.
const credentialName = `(?:authorization|token|secret|password|api[_-]?key)`

// credentialKey and credentialValue redact secret names and values from model discovery errors.
var (
	credentialKey   = regexp.MustCompile(`(?i)` + credentialName + `$`)
	credentialValue = regexp.MustCompile(`(?i)(bearer\s+|` + credentialName + `"?\s*[:=]\s*)` +
		`(?:"(?:\\.|[^"\\])*"|(?:bearer\s+|basic\s+)?[^"\s,;}]+)`)
)

// modelDiagnostic scrubs the launch proof and credential values from a model discovery error.
func modelDiagnostic(err error, plan launch.Plan) string {
	const redacted = "[redacted]"
	message := strings.ReplaceAll(err.Error(), plan.Proof, redacted)
	for key, value := range plan.Env {
		if value != "" && credentialKey.MatchString(key) {
			message = strings.ReplaceAll(message, value, redacted)
		}
	}
	return credentialValue.ReplaceAllString(message, "$1"+redacted)
}

// models pages through model/list and extracts visible models and advertised image support.
func (t *Transport) models(ctx context.Context, provider string) ([]chat.Model, map[string]chat.ImageLimits, error) {
	params := map[string]any{"includeHidden": true}
	if provider != "" {
		params["modelProvider"] = provider
	}
	var models []chat.Model
	const imageModality = "image"
	imageLimits := make(map[string]chat.ImageLimits)
	for {
		raw, err := t.Call(ctx, listModels, params, ignoreNotification)
		if err != nil {
			return nil, nil, err
		}
		var page struct {
			Data []struct {
				Name       string   `json:"model"`
				Hidden     bool     `json:"hidden"`
				Modalities []string `json:"inputModalities"`
				Efforts    []struct {
					Value string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			Cursor string `json:"nextCursor"`
		}
		if err = json.Unmarshal(raw, &page); err != nil {
			return nil, nil, fmt.Errorf("read Codex models: %w", err)
		}
		for _, v := range page.Data {
			if v.Name == "" {
				continue
			}
			if slices.Contains(v.Modalities, imageModality) {
				imageLimits[v.Name] = chat.ImageLimits{
					Supported:     true,
					MaxPerMessage: mo.None[int32](),
					MaxPerRequest: mo.None[int32](),
				}
			}
			if v.Hidden {
				continue
			}
			thinking := make([]string, 0, len(v.Efforts))
			for _, e := range v.Efforts {
				thinking = append(thinking, e.Value)
			}
			models = append(models, chat.Model{
				Name:      v.Name,
				Thinking:  thinking,
				ModelOnly: len(thinking) == 0,
			})
		}
		if page.Cursor == "" {
			return models, imageLimits, nil
		}
		params["cursor"] = page.Cursor
	}
}

// publish emits the current thread capabilities as a barrier event.
func (c sessionControls) publish(ctx context.Context) error {
	e := uc.NewBarrierEvent(uc.CapabilitiesChanged, c.epoch)
	e.Capabilities = c.caps
	return e.Publish(ctx, c.events)
}

// observeSettings updates the effective selection and revision from a thread/settings/updated notice.
func (t *Transport) observeSettings(ctx context.Context, f framing.Envelope) error {
	var n struct {
		Thread   string `json:"threadId"`
		Settings struct {
			Model  string `json:"model"`
			Effort string `json:"effort"`
		} `json:"threadSettings"`
	}
	if err := json.Unmarshal(f.Params, &n); err != nil {
		return err
	}
	c := &t.controls
	if n.Thread != c.thread {
		return nil
	}
	c.caps.Revision++
	c.caps.Effective = mo.Some(chat.Selection{
		Model:    n.Settings.Model,
		Thinking: n.Settings.Effort,
	})
	return c.publish(ctx)
}

// Select requires a thread-scoped readback, not just an empty JSON-RPC result.
func (t *Transport) Select(ctx context.Context, want chat.Selection) error {
	c := &t.controls
	if !c.caps.Supports(want) {
		return errors.New("unsupported Codex model or reasoning effort")
	}
	if c.caps.Effective == mo.Some(want) {
		return nil
	}
	before := c.caps.Revision
	params := map[string]string{framing.NativeThreadKey: c.thread, "model": want.Model}
	if want.Thinking != "" {
		params["effort"] = want.Thinking
	}
	if _, err := t.Call(ctx, updateSettings, params, ignoreNotification); err != nil {
		return err
	}
	for before == c.caps.Revision {
		frame, err := t.Receive(ctx, nil)
		if err != nil {
			return fmt.Errorf("await effective Codex settings: %w", err)
		}
		if dispatchErr := t.Dispatch(ctx, frame, ignoreNotification); dispatchErr != nil {
			return dispatchErr
		}
	}
	actual := c.caps.Effective.OrEmpty()
	if actual != want {
		return fmt.Errorf(
			"effective Codex selection %s / %s instead of %s / %s",
			actual.Model,
			actual.Thinking,
			want.Model,
			want.Thinking,
		)
	}
	return nil
}
