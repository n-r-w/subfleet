package codex

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// denyApproval keeps native execution non-interactive.
const denyApproval = "never"

// nativeIdentity represents the thread or turn in an acquisition response.
type nativeIdentity struct {
	ID string `json:"id"`
}

// acquire negotiates stdio, then persists a new thread ID or verifies the saved ID.
func (s *protocol) acquire(ctx context.Context, saved string) error {
	const clientName, clientTitle, clientVersion = "subfleet", "Subfleet", "0.1.0"
	noop := func(envelope) error { return nil }
	params := map[string]any{
		"clientInfo":   map[string]string{"name": clientName, "title": clientTitle, "version": clientVersion},
		"capabilities": map[string]bool{"experimentalApi": true},
	}
	if _, err := s.call(ctx, initialize, params, noop); err != nil {
		return err
	}
	notice := map[string]string{rpcVersionKey: rpcVersion, rpcMethodKey: initialized}
	if err := s.writeFrame(ctx, initialized, notice, noop); err != nil {
		return err
	}
	method := threadStart
	params = map[string]any{
		"cwd": s.handle.request.PhysicalCWD, "approvalPolicy": denyApproval, "sandbox": s.plan.Mode,
	}
	if s.plan.Model != "" {
		params["model"] = s.plan.Model
	}
	if s.plan.Instructions != "" {
		params["developerInstructions"] = s.plan.Instructions
	}
	if saved != "" {
		method = threadResume
		params[nativeThreadKey], params["excludeTurns"] = saved, true
	}
	raw, err := s.call(ctx, method, params, noop)
	if err != nil {
		return err
	}
	var reply struct {
		Thread nativeIdentity `json:"thread"`
	}
	if decodeErr := json.Unmarshal(raw, &reply); decodeErr != nil {
		return fmt.Errorf("decode Codex %s result %s: %w", method, raw, decodeErr)
	}
	id := reply.Thread.ID
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("invalid Codex %s result without thread identity: %s", method, raw)
	}
	if saved != "" {
		if id != saved {
			return fmt.Errorf("invalid Codex %s thread %q, expected saved thread %q", method, id, saved)
		}
	} else {
		bound := session.NewBackendBoundEvent(s.handle.request.Epoch, id)
		if bindErr := bound.Publish(ctx, s.handle.events); bindErr != nil {
			return bindErr
		}
	}
	s.thread = id
	return nil
}
