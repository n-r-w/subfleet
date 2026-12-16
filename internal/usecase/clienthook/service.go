package clienthook

import (
	"context"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

// Service orchestrates provider-neutral client-side lifecycle hooks.
type Service struct {
	daemon      DaemonClient
	store       StateStore
	checkpoints CheckpointReader
}

var _ hook.Runner = (*Service)(nil)

// New creates a client hook service with daemon, state store, and optional checkpoint reader.
func New(daemon DaemonClient, store StateStore, checkpoints CheckpointReader) *Service {
	return &Service{
		daemon:      daemon,
		store:       store,
		checkpoints: checkpoints,
	}
}

// SessionStart initializes or binds a session with the daemon, persists local state, and formats startup context.
func (s *Service) SessionStart(ctx context.Context, req hook.SessionStartInput) (string, error) {
	if s.daemon == nil {
		return "", nil
	}
	resp, err := s.daemon.SessionStart(ctx, SessionStartRequest{
		SessionID: req.BoundSession,
		CWD:       strings.TrimSpace(req.CWD),
	})
	if err != nil {
		return "", err
	}
	if resp.OrchestratorToken != "" && req.ConversationID != "" && s.store != nil {
		_ = s.store.SaveSessionStart(req.ConversationID, resp.OrchestratorToken)
	}
	if req.CheckpointSource != "" && s.checkpoints != nil && req.ConversationID != "" && s.store != nil {
		if step, found, cpErr := s.checkpoints.LatestCheckpointStep(req.CheckpointSource); cpErr == nil && found {
			_ = s.store.SetCheckpoint(req.ConversationID, step)
		}
	}
	return formatSessionStart(formatOptions{
		WorkflowTakesToken: !req.BoundSession.IsPresent(),
		ManagedByHooks:     req.ManagedByHooks,
	}, resp), nil
}

// RecordToken persists a non-empty orchestrator token for conversationID.
func (s *Service) RecordToken(conversationID, token string) error {
	token = strings.TrimSpace(token)
	if conversationID == "" || token == "" || s.store == nil {
		return nil
	}
	return s.store.UpdateToken(conversationID, token)
}

// Restore restores live Subfleet state after compaction or resume, preserving checkpoint gating and fallback rules.
func (s *Service) Restore(ctx context.Context, req hook.RestoreInput) (string, error) {
	if req.RequireCheckpoint {
		return s.restoreWithCheckpoint(ctx, req)
	}
	return s.restoreDirect(ctx, req)
}

// restoreWithCheckpoint handles checkpoint-gated restore (branches a, b, and c).
func (s *Service) restoreWithCheckpoint(ctx context.Context, req hook.RestoreInput) (string, error) {
	if req.CheckpointSource == "" || s.checkpoints == nil {
		return "", nil
	}
	latestStep, found, err := s.checkpoints.LatestCheckpointStep(req.CheckpointSource)
	if err != nil || !found {
		return "", err
	}
	state := s.loadConversationState(req.ConversationID)
	if latestStep <= state.LastCheckpointStep || s.daemon == nil {
		return "", nil
	}
	resp, err := s.daemon.Restore(ctx, RestoreRequest{
		SessionID:         req.BoundSession,
		OrchestratorToken: state.OrchestratorToken,
	})
	if err != nil {
		return "", err
	}
	if s.store != nil && req.ConversationID != "" {
		_ = s.store.SetCheckpoint(req.ConversationID, latestStep)
	}
	return formatRestore(formatOptions{
		WorkflowTakesToken: !req.BoundSession.IsPresent(),
		ManagedByHooks:     req.ManagedByHooks,
	}, resp), nil
}

// restoreDirect handles non-checkpoint-gated restore with optional top-level SessionStart fallback (branch d).
func (s *Service) restoreDirect(ctx context.Context, req hook.RestoreInput) (string, error) {
	if s.daemon == nil {
		return "", nil
	}
	state := s.loadConversationState(req.ConversationID)
	if !req.BoundSession.IsPresent() && state.OrchestratorToken == "" {
		if req.FallbackToSessionStart {
			return s.fallbackSessionStart(ctx, req)
		}
		return "", nil
	}
	resp, err := s.daemon.Restore(ctx, RestoreRequest{
		SessionID:         req.BoundSession,
		OrchestratorToken: state.OrchestratorToken,
	})
	if err != nil {
		return "", err
	}
	msg := formatRestore(formatOptions{
		WorkflowTakesToken: !req.BoundSession.IsPresent(),
		ManagedByHooks:     req.ManagedByHooks,
	}, resp)
	if msg == "" && req.FallbackToSessionStart && !req.BoundSession.IsPresent() {
		return s.fallbackSessionStart(ctx, req)
	}
	return msg, nil
}

// fallbackSessionStart runs SessionStart for top-level sessions when restore has no prior state.
func (s *Service) fallbackSessionStart(ctx context.Context, req hook.RestoreInput) (string, error) {
	return s.SessionStart(ctx, hook.SessionStartInput{
		ConversationID:   req.ConversationID,
		CWD:              req.CWD,
		BoundSession:     req.BoundSession,
		ManagedByHooks:   req.ManagedByHooks,
		CheckpointSource: "",
	})
}

// loadConversationState reads saved hook state or returns a default NoCheckpoint state.
func (s *Service) loadConversationState(conversationID string) ConversationState {
	if s.store != nil && conversationID != "" {
		if loaded, err := s.store.Load(conversationID); err == nil {
			return loaded
		}
	}
	return ConversationState{
		OrchestratorToken:  "",
		LastCheckpointStep: NoCheckpoint,
		UpdatedAt:          time.Time{},
	}
}
