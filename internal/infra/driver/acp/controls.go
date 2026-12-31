package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// option resolves the active ConfigOption for an ACP category using profile fallback IDs.
func (p *protocol) option(category string) handshake.ConfigOption {
	return handshake.SelectOption(p.options, category, p.optionFallbacks())
}

// capabilities builds the current chat.Capabilities snapshot from live options, cache, and commands.
func (p *protocol) capabilities() chat.Capabilities {
	model := p.option(handshake.CategoryModel)
	thinking := p.option(handshake.CategoryThoughtLevel)
	actual := chat.Selection{
		Model:    model.CurrentValue,
		Thinking: thinking.CurrentValue,
	}
	steer := p.profile.SupportsSteering(p.caps)
	_, compact := p.compactionCommand()
	commands := p.coalescer.Commands(p.sessionID)
	caps := chat.Capabilities{
		CommandsPending: commands == nil,
		Compact:         compact != "",
		Revision:        p.revision,
		Effective:       mo.TupleToOption(actual, model.CurrentValue != ""),
		Models:          nil,
		Commands:        nil,
		Steer:           steer,
		SteerImages:     steer && p.caps.Images,
		Images:          nil,
		Provisional:     false,
		ImageKnown:      true,
	}
	imageLimits := chat.ImageLimits{
		Supported:     p.caps.Images,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.None[int32](),
	}
	if imageLimits.Supported {
		caps.Images = map[string]chat.ImageLimits{actual.Model: imageLimits}
	}
	observed := p.thinking.observedFor(p.snapshot)
	for _, name := range model.Values() {
		if imageLimits.Supported {
			caps.Images[name] = imageLimits
		}
		// Prefer live ACP options for the active model, then live-observed levels across sessions,
		// and finally profile-probed thinking levels for models not yet observed.
		var levels []string
		switch {
		case name == actual.Model:
			levels = thinking.Values()
		case len(observed[name]) > 0:
			levels = observed[name]
		case len(p.modelThinking[name]) > 0:
			levels = slices.Clone(p.modelThinking[name])
		}
		caps.Models = append(caps.Models, chat.Model{
			Name:      name,
			Thinking:  levels,
			ModelOnly: true,
		})
	}
	commandKind := chat.Standalone
	if pbc, ok := p.profile.(PromptBoundCommandsProfile); ok && pbc.PromptBoundCommands() {
		commandKind = chat.PromptBound
	}
	for _, cmd := range commands {
		if cmd.Name == "" || strings.ContainsAny(cmd.Name, "/ \t\r\n") {
			continue
		}
		caps.Commands = append(caps.Commands, chat.Command{
			Name:        "/" + cmd.Name,
			Source:      protocolName,
			Kind:        commandKind,
			Description: cmd.Description,
		})
	}
	return caps
}

// recordObservedThinking stores the active model's advertised thinking tiers in the shared cache.
func (p *protocol) recordObservedThinking() {
	model := p.option(handshake.CategoryModel)
	thinking := p.option(handshake.CategoryThoughtLevel)
	p.thinking.recordObserved(p.snapshot, model.CurrentValue, thinking.Values())
}

// refreshModelThinking probes per-model thinking tiers when the profile implements ModelThinkingProfile.
func (p *protocol) refreshModelThinking(ctx context.Context) {
	mtp, ok := p.profile.(ModelThinkingProfile)
	if !ok {
		return
	}
	models := p.option(handshake.CategoryModel).Values()
	if len(models) == 0 {
		return
	}
	p.modelThinking = p.thinking.probe(ctx, p.snapshot, models, mtp)
}

// publishCapabilities increments the capability revision and emits CapabilitiesChanged.
func (p *protocol) publishCapabilities(ctx context.Context) error {
	p.revision++
	event := executionuc.NewBarrierEvent(executionuc.CapabilitiesChanged, p.handle.request.Epoch)
	event.Capabilities = p.capabilities()
	return p.emit(ctx, event)
}

// controlUpdate consumes replacements even while idle, never as turn evidence.
// Commands can arrive before session/new returns its ID and are stored by ID.
func (p *protocol) controlUpdate(ctx context.Context, raw jsontext.Value) bool {
	const configUpdate = "config_option_update"
	var params struct {
		Session string `json:"sessionId"`
		Update  struct {
			Kind    string                   `json:"sessionUpdate"`
			Options []handshake.ConfigOption `json:"configOptions"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil || params.Session == "" ||
		p.sessionID != "" && params.Session != p.sessionID {
		return true
	}
	switch params.Update.Kind {
	case updates.KindCommands:
		p.coalescer.Handle(raw, false)
	case configUpdate:
		p.options = params.Update.Options
		p.recordObservedThinking()
	default:
		return false
	}
	if p.sessionID != "" {
		if err := p.publishCapabilities(ctx); err != nil {
			p.loss = err
		}
	}
	return true
}

// observeUsage records usage_update notifications for managed and delegated sessions, buffering pre-bind reports by ID.
// Context footprint and cumulative session cost decode independently; suppressUsage suppresses only context.
func (p *protocol) observeUsage(ctx context.Context, raw jsontext.Value) {
	var params struct {
		Session string `json:"sessionId"`
		Update  struct {
			Kind string           `json:"sessionUpdate"`
			Used mo.Option[int64] `json:"used"`
			Size mo.Option[int64] `json:"size"`
			Cost *struct {
				Amount   mo.Option[float64] `json:"amount"`
				Currency string             `json:"currency"`
			} `json:"cost"`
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
	if params.Update.Cost != nil {
		if amount, hasAmount := params.Update.Cost.Amount.Get(); hasAmount {
			p.recordSessionCost(ctx, params.Session, execution.SessionCost{
				Amount:   amount,
				Currency: params.Update.Cost.Currency,
			})
		}
	}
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

// recordSessionCost buffers or emits a validated ACP cumulative session cost snapshot.
func (p *protocol) recordSessionCost(ctx context.Context, sessionID string, cost execution.SessionCost) {
	if !cost.Valid() {
		return
	}
	sessionUsage := execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.Some(cost),
	}
	if p.sessionID == "" {
		if p.pendingSessionUsage == nil {
			p.pendingSessionUsage = make(map[string]execution.SessionUsage)
		}
		p.pendingSessionUsage[sessionID] = sessionUsage
		return
	}
	_ = p.emit(ctx, executionuc.NewSessionUsageEvent(p.handle.request.Epoch, sessionUsage))
}

// flushPendingUsage emits any pre-bind context and session usage recorded for the bound session and clears the buffers.
func (p *protocol) flushPendingUsage(ctx context.Context) {
	if usage, ok := p.pendingUsage[p.sessionID]; ok {
		_ = p.emit(ctx, executionuc.NewContextUsageEvent(p.handle.request.Epoch, mo.Some(usage)))
	}
	if sessionUsage, ok := p.pendingSessionUsage[p.sessionID]; ok {
		_ = p.emit(ctx, executionuc.NewSessionUsageEvent(p.handle.request.Epoch, sessionUsage))
	}
	p.pendingUsage = nil
	p.pendingSessionUsage = nil
}

// selectSettings applies requested model and thinking settings and republishes capabilities.
func (p *protocol) selectSettings(ctx context.Context, choice chat.Selection) error {
	caps := p.capabilities()
	if !p.sub.Managed || p.sub.Active() {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	if !caps.CanApplySaved(choice) {
		mismatch := selectionMismatchError(fmt.Errorf("ACP session does not offer %q", formatSelectionChoice(choice)))
		selection, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		if publishErr := p.publishCapabilities(selection); publishErr != nil {
			return errors.Join(mismatch, publishErr)
		}
		return mismatch
	}
	if caps.Confirms(choice) {
		return nil
	}
	selection, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	err := p.applySettings(selection, p.rpc, choice)
	if publishErr := p.publishCapabilities(selection); publishErr != nil {
		return errors.Join(err, publishErr)
	}
	return err
}

// Apply the model first: the returned configOptions supersede the entire
// catalog, including the choices and effective value for reasoning.
func (p *protocol) applySettings(ctx context.Context, call handshake.CallFunc, choice chat.Selection) error {
	p.recordObservedThinking()
	settings := []struct{ category, value string }{
		{handshake.CategoryModel, choice.Model}, {handshake.CategoryThoughtLevel, choice.Thinking},
	}
	for i, setting := range settings {
		opt := p.option(setting.category)
		if setting.value == "" || opt.CurrentValue == setting.value {
			continue
		}
		// Classify absent or unadvertised options separately from transport/RPC errors.
		if opt.ID == "" || !slices.Contains(opt.Values(), setting.value) {
			return selectionMismatchError(
				fmt.Errorf("ACP %s option %q does not offer %q", setting.category, opt.ID, setting.value),
			)
		}
		next, err := opt.Select(ctx, call, p.sessionID, setting.value)
		if err != nil {
			return err
		}
		p.options = next
		p.recordObservedThinking()
		// A later setter can reset an earlier selection as well.
		for _, expected := range settings[:i+1] {
			actual := p.option(expected.category).CurrentValue
			if expected.value != "" && actual != expected.value {
				return selectionMismatchError(
					fmt.Errorf("ACP %s requested %q, confirmed %q", expected.category, expected.value, actual),
				)
			}
		}
	}
	return nil
}

// selectionMismatchError wraps a pre-write option unavailability or readback mismatch in SelectionMismatchError.
func selectionMismatchError(cause error) executionuc.SelectionMismatchError {
	return executionuc.SelectionMismatchError{
		Cause:  cause,
		Reason: cause.Error(),
	}
}

// formatSelectionChoice renders a model and optional thinking tier for mismatch diagnostics.
func formatSelectionChoice(choice chat.Selection) string {
	if choice.Thinking == "" {
		return choice.Model
	}
	return choice.Model + "/" + choice.Thinking
}
