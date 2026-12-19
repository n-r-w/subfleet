package clienthook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	msg, err := s.start(ctx, req, "")
	if err != nil && req.IncludeInstructions && req.BoundSession.IsAbsent() {
		s.invalidateInstructions(req.ConversationID)
	}
	return msg, err
}

// start calls daemon SessionStart, persists token and optional checkpoint cursor, and formats startup context.
func (s *Service) start(ctx context.Context, req hook.SessionStartInput, previousDigest string) (string, error) {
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
	digest := instructionDigest(resp.OrchestratorInstructions, req.IncludeInstructions)
	if (resp.OrchestratorToken != "" || (req.IncludeInstructions && req.BoundSession.IsAbsent())) &&
		req.ConversationID != "" &&
		s.store != nil {
		_ = s.store.SaveSessionStart(req.ConversationID, resp.OrchestratorToken, digest)
	}
	if req.CheckpointSource != "" && s.checkpoints != nil && req.ConversationID != "" && s.store != nil {
		if step, found, cpErr := s.checkpoints.LatestCheckpointStep(req.CheckpointSource); cpErr == nil && found {
			_ = s.store.SetCheckpoint(req.ConversationID, step)
		}
	}
	msg := formatSessionStart(formatOptions{
		WorkflowTakesToken: !req.BoundSession.IsPresent(),
		ManagedByHooks:     req.ManagedByHooks,
	}, resp)
	// A new conversation can inherit instructions without inheriting the parent token.
	return withInstructions(
		msg,
		resp.OrchestratorInstructions,
		!req.InheritsInstructions && digest != previousDigest,
	), nil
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
	msg, err := s.restoreDirect(ctx, req)
	if err != nil && req.IncludeInstructions && !req.RetainsInstructions && req.BoundSession.IsAbsent() {
		s.invalidateInstructions(req.ConversationID)
	}
	return msg, err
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
	msg := formatRestore(formatOptions{
		WorkflowTakesToken: !req.BoundSession.IsPresent(),
		ManagedByHooks:     req.ManagedByHooks,
	}, resp)
	return withInstructions(msg, resp.OrchestratorInstructions, req.IncludeInstructions), nil
}

// restoreDirect handles non-checkpoint-gated restore with top-level SessionStart fallback (branch d).
func (s *Service) restoreDirect(ctx context.Context, req hook.RestoreInput) (string, error) {
	if s.daemon == nil {
		return "", nil
	}
	state := s.loadConversationState(req.ConversationID)
	var previousDigest string
	if req.RetainsInstructions {
		previousDigest = state.InstructionDigest
	}
	if !req.BoundSession.IsPresent() && state.OrchestratorToken == "" {
		return s.fallbackSessionStart(ctx, req, previousDigest)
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
	if msg == "" && !req.BoundSession.IsPresent() {
		return s.fallbackSessionStart(ctx, req, previousDigest)
	}
	digest := instructionDigest(resp.OrchestratorInstructions, req.IncludeInstructions)
	if req.IncludeInstructions && digest != state.InstructionDigest && s.store != nil && req.ConversationID != "" {
		_ = s.store.SaveSessionStart(req.ConversationID, resp.OrchestratorToken, digest)
	}
	return withInstructions(msg, resp.OrchestratorInstructions, digest != previousDigest), nil
}

// fallbackSessionStart runs SessionStart for top-level sessions when restore has no prior state.
func (s *Service) fallbackSessionStart(
	ctx context.Context,
	req hook.RestoreInput,
	previousDigest string,
) (string, error) {
	return s.start(ctx, hook.SessionStartInput{
		InheritsInstructions: false,
		IncludeInstructions:  req.IncludeInstructions,
		ConversationID:       req.ConversationID,
		CWD:                  req.CWD,
		BoundSession:         req.BoundSession,
		ManagedByHooks:       req.ManagedByHooks,
		CheckpointSource:     "",
	}, previousDigest)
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
		InstructionDigest:  "",
		LastCheckpointStep: NoCheckpoint,
		UpdatedAt:          time.Time{},
	}
}

// withInstructions keeps the operator's original text outside the structured hook state.
func withInstructions(msg, instructions string, include bool) string {
	if !include || instructions == "" {
		return msg
	}
	if msg == "" {
		return instructions
	}
	return instructions + "\n\n" + msg
}

// instructionDigest identifies previously delivered instructions without storing their text.
func instructionDigest(text string, include bool) string {
	if !include || text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// invalidateInstructions allows the next resume to recover after a failed context reset.
func (s *Service) invalidateInstructions(conversationID string) {
	state := s.loadConversationState(conversationID)
	if state.InstructionDigest != "" {
		_ = s.store.SaveSessionStart(conversationID, state.OrchestratorToken, "")
	}
}
