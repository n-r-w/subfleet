package suggestions

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/promptsuggestion"
)

// generate owns the session until it publishes the next prefix or retires it.
func (s *Service) generate(ctx context.Context, id string, current *entry, prior epoch) {
	result, err := s.suggest(ctx, id, current, &prior)
	ttl := idleTTL
	if err != nil {
		// Release the failed backend before retrying with a fresh history window.
		prior.retire()
		ttl = failureCooldown
		if !errors.Is(ctx.Err(), context.Canceled) {
			slog.WarnContext(ctx, "prompt suggestion failed", "chat_id", id, "error", err)
		}
	}
	s.mu.Lock()
	if s.chats[id] != current {
		s.mu.Unlock()
		prior.retire()
		return
	}
	defer s.mu.Unlock()
	current.cancel = nil
	current.prefix = prior
	current.result = mo.Some(result)
	current.expiry = time.AfterFunc(ttl, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.chats[id] == current {
			s.remove(id, current)
		}
	})
}

// suggest checks global eligibility before projecting chat history.
func (s *Service) suggest(ctx context.Context, id string, current *entry, prefix *epoch) (web.PromptSuggestion, error) {
	var result web.PromptSuggestion
	resolved, err := s.settings.Resolve(ctx, promptsuggestion.Namespace, mo.None[string]())
	if err != nil {
		return result, err
	}
	prefs := promptsuggestion.DecodeSettings(resolved)
	if !prefs.Enabled {
		return result, nil
	}
	raw, _ := resolved.String(promptsuggestion.FieldInterval)
	interval, valid := promptsuggestion.ParseInterval(raw)
	if !valid {
		return result, errors.New("invalid prompt suggestion interval")
	}
	if !s.admit(id, current, interval, false) {
		result.Pending = true
		return result, nil
	}
	h, input, err := s.input(ctx, id, prefix)
	if err != nil || input == "" {
		return result, err
	}
	result.TurnID = strconv.FormatInt(h.LatestTurnID, 10)
	if prefix.session.Close == nil {
		// Publish membership before reading the override so concurrent writes cancel this generation.
		s.mu.Lock()
		current.project = h.ProjectKey
		s.mu.Unlock()
		if h.ProjectKey != "" {
			resolved, err = s.settings.Resolve(ctx, promptsuggestion.Namespace, mo.Some(h.ProjectKey))
			if err != nil {
				return result, err
			}
			prefs = promptsuggestion.DecodeSettings(resolved)
		}
		prefix.session, err = s.runner.OpenSuggestion(ctx, OpenRequest{
			Backend: prefs.Backend,
			Model:   prefs.Model,
			Effort:  prefs.Thinking,
			System:  prefs.Prompt,
		})
		if err != nil {
			return result, err
		}
	}
	// Another chat may have started while history and the session were prepared.
	if !s.admit(id, current, interval, true) {
		result.Pending = true
		return result, nil
	}
	reply, err := prefix.session.Generate(ctx, input)
	if err != nil {
		return result, err
	}
	result.Suggestion = strings.TrimSpace(reply)
	if result.Suggestion == "" {
		return result, errors.New("empty prompt suggestion")
	}
	prefix.cursor = h.Cursor
	prefix.input = input
	return result, nil
}

// admit defers to the next live composer poll instead of scheduling unattended work.
// Only the final check immediately before Generate consumes the slot.
func (s *Service) admit(id string, current *entry, interval time.Duration, start bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats[id] != current {
		return false
	}
	now := time.Now()
	if next := s.lastStart.Add(interval); now.Before(next) {
		current.retryAt = next
		return false
	}
	if start {
		s.lastStart = now
	}
	return true
}

// input requests a fresh history window only for an initial seed or a rollover.
func (s *Service) input(ctx context.Context, id string, prefix *epoch) (History, string, error) {
	h, err := s.history.SuggestionHistory(ctx, id, prefix.cursor)
	if err != nil || h.LatestOutcome.IsNone() {
		return h, "", err
	}
	// A session may have opened but lost admission before its first successful seed.
	if prefix.input != "" {
		if input, fits := prefix.extend(h.Turns); fits {
			return h, input, nil
		}
		prefix.retire()
		h, err = s.history.SuggestionHistory(ctx, id, 0)
		if err != nil || h.LatestOutcome.IsNone() {
			return h, "", err
		}
	}
	return h, seed(h), nil
}
