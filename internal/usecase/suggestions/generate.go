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
		// Failed appends may have changed native history; never reuse an uncertain prefix.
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
	reply, err := prefix.session.Append(ctx, input)
	if err != nil {
		return result, err
	}
	result.Suggestion = strings.TrimSpace(reply)
	if result.Suggestion == "" {
		return result, errors.New("empty prompt suggestion")
	}
	prefix.cursor = h.Cursor
	prefix.size += len(input)
	return result, nil
}

// input requests a fresh history window only for an initial seed or a rollover.
func (s *Service) input(ctx context.Context, id string, prefix *epoch) (History, string, error) {
	h, err := s.history.SuggestionHistory(ctx, id, prefix.cursor)
	if err != nil || h.LatestOutcome.IsNone() {
		return h, "", err
	}
	if prefix.session.Close != nil {
		if delta, fits := prefix.delta(h.Turns); fits {
			return h, delta, nil
		}
		prefix.retire()
		h, err = s.history.SuggestionHistory(ctx, id, 0)
		if err != nil || h.LatestOutcome.IsNone() {
			return h, "", err
		}
	}
	return h, seed(h), nil
}
