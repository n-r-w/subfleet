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
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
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
	// provider is the modelProvider reported when the thread was acquired.
	provider string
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
	hasLaunchOverride bool,
	events chan<- uc.DriverEvent,
) error {
	// Codex materializes a fresh rollout only on user input, not thread/start.
	wantModel, wantEffort := plan.Model, plan.Effort
	if hasLaunchOverride {
		// Relax only model/effort equality for fresh launch overrides while keeping policy checks strict.
		wantModel, wantEffort = "", ""
	}
	if err := checkThread(raw, req.PhysicalCWD, wantModel, wantEffort); err != nil {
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
	models, imageLimits, err := t.ListModels(ctx, initial.Provider)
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
		Provisional:     false,
		ImageKnown:      true,
	}
	if initial.Model != "" {
		caps.Effective = mo.Some(chat.Selection{
			Model:    initial.Model,
			Thinking: initial.Effort,
		})
	}
	t.controls = sessionControls{
		thread:   id,
		provider: initial.Provider,
		epoch:    epoch,
		events:   events,
		caps:     caps,
	}
	if bindErr := t.BindUsage(ctx, id, epoch); bindErr != nil {
		return bindErr
	}
	return t.controls.publish(ctx, t.controls.caps)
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
	credentialKey   = regexp.MustCompile(`(?i)(?:^|[_-])` + credentialName + `(?:$|[_-])`)
	credentialValue = regexp.MustCompile(`(?i)(bearer\s+|` + credentialName + `"?\s*[:=]\s*)` +
		`(?:"(?:\\.|[^"\\])*"|(?:bearer\s+|basic\s+)?[^"\s,;}]+)`)
)

// modelDiagnostic scrubs the launch proof and credential values from a model discovery error.
func modelDiagnostic(err error, plan launch.Plan) string {
	return RedactDiagnostic(err.Error(), plan.Proof, plan.Env)
}

// RedactDiagnostic scrubs an optional proof, configured secret env values, and inline credential patterns.
func RedactDiagnostic(message, proof string, env map[string]string) string {
	const redacted = "[redacted]"
	if proof != "" {
		message = strings.ReplaceAll(message, proof, redacted)
	}
	secrets := make([]string, 0, len(env))
	for key, value := range env {
		if value != "" && credentialKey.MatchString(key) {
			secrets = append(secrets, value)
		}
	}
	message = common.ReplaceSecrets(message, secrets, redacted)
	return credentialValue.ReplaceAllString(message, "$1"+redacted)
}

// SanitizeError returns an error with sensitive values redacted while preserving context sentinels.
func SanitizeError(err error, proof string, env map[string]string) error {
	return common.SanitizeError(err, func(text string) string {
		return RedactDiagnostic(text, proof, env)
	})
}

// EffectiveSelection returns the thread's latest confirmed model and thinking selection.
func (t *Transport) EffectiveSelection() (chat.Selection, bool) {
	return t.controls.caps.Effective.Get()
}

// isSelectionRejectionRPCError reports whether err is a native JSON-RPC error rejecting a model or reasoning effort.
func isSelectionRejectionRPCError(err error) bool {
	rpc, ok := errors.AsType[framing.RPCError](err)
	if !ok || rpc.Code == nil || *rpc.Code == framing.MethodNotFound {
		return false
	}
	text := strings.ToLower(rpc.Message)
	if len(rpc.Data) != 0 && rpc.Data.Kind() != 'n' {
		text += " " + strings.ToLower(string(rpc.Data))
	}
	if !containsAny(text, "model", "effort", "reasoning") {
		return false
	}
	return !containsAny(
		text,
		"unauth",
		"authenticat",
		"login",
		"credential",
		"api key",
		"api_key",
		"token",
		"sandbox",
		"approval",
		"cwd",
		"working directory",
		"workspace",
		"mcp",
		"rate limit",
		"quota",
	)
}

// containsAny reports whether text contains at least one of the provided substrings.
func containsAny(text string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}

// ListModels pages through model/list and extracts visible models and advertised image support.
func (t *Transport) ListModels(
	ctx context.Context,
	provider string,
) ([]chat.Model, map[string]chat.ImageLimits, error) {
	params := map[string]any{"includeHidden": true}
	if provider != "" {
		params["modelProvider"] = provider
	}
	var models []chat.Model
	const imageModality = "image"
	imageLimits := make(map[string]chat.ImageLimits)
	seenCursors := make(map[string]struct{})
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
		if _, repeated := seenCursors[page.Cursor]; repeated {
			return nil, nil, fmt.Errorf("repeated Codex model/list pagination cursor %q", page.Cursor)
		}
		seenCursors[page.Cursor] = struct{}{}
		params["cursor"] = page.Cursor
	}
}

// Refresh rediscovers live model capabilities on the acquired thread without dropping prior controls on failure.
func (t *Transport) Refresh(ctx context.Context, env map[string]string) error {
	c := &t.controls
	if c.thread == "" {
		return uc.ErrStaleHandle
	}
	models, imageLimits, err := t.ListModels(ctx, c.provider)
	if err != nil {
		return SanitizeError(err, "", env)
	}
	candidate := c.caps
	candidate.Models = models
	candidate.Images = imageLimits
	candidate.ImageKnown = true
	candidate.Provisional = false
	if !c.caps.Provisional && c.caps.SameInventory(candidate) {
		return nil
	}
	candidate.Revision++
	if pubErr := c.publish(ctx, candidate); pubErr != nil {
		return pubErr
	}
	c.caps = candidate
	return nil
}

// publish emits the provided thread capabilities as a barrier event.
func (c sessionControls) publish(ctx context.Context, caps chat.Capabilities) error {
	e := uc.NewBarrierEvent(uc.CapabilitiesChanged, c.epoch)
	e.Capabilities = caps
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
	candidate := c.caps
	candidate.Revision++
	candidate.Effective = mo.Some(chat.Selection{
		Model:    n.Settings.Model,
		Thinking: n.Settings.Effort,
	})
	if err := c.publish(ctx, candidate); err != nil {
		return err
	}
	c.caps = candidate
	return nil
}

// Select requires a thread-scoped readback, not just an empty JSON-RPC result.
func (t *Transport) Select(ctx context.Context, want chat.Selection, env map[string]string) error {
	c := &t.controls
	if !c.caps.Supports(want) {
		cause := errors.New("unsupported Codex model or reasoning effort")
		return uc.SelectionMismatchError{
			Cause:  cause,
			Reason: cause.Error(),
		}
	}
	if c.caps.Confirms(want) {
		return nil
	}
	before := c.caps.Revision
	params := map[string]string{framing.NativeThreadKey: c.thread, "model": want.Model}
	if want.Thinking != "" {
		params["effort"] = want.Thinking
	}
	if _, err := t.Call(ctx, updateSettings, params, ignoreNotification); err != nil {
		if isSelectionRejectionRPCError(err) {
			safeErr := SanitizeError(err, "", env)
			return uc.SelectionMismatchError{
				Cause:  safeErr,
				Reason: safeErr.Error(),
			}
		}
		return SanitizeError(err, "", env)
	}
	for before == c.caps.Revision {
		frame, err := t.Receive(ctx, nil)
		if err != nil {
			return SanitizeError(fmt.Errorf("await effective Codex settings: %w", err), "", env)
		}
		if dispatchErr := t.Dispatch(ctx, frame, ignoreNotification); dispatchErr != nil {
			return SanitizeError(dispatchErr, "", env)
		}
	}
	if !c.caps.Confirms(want) {
		actual := c.caps.Effective.OrEmpty()
		cause := fmt.Errorf(
			"effective Codex selection %s / %s instead of %s / %s",
			actual.Model,
			actual.Thinking,
			want.Model,
			want.Thinking,
		)
		return uc.SelectionMismatchError{
			Cause:  cause,
			Reason: cause.Error(),
		}
	}
	return nil
}
