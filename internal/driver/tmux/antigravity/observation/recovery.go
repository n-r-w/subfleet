package observation

import (
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet/internal/driver/tmux"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/status"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/transcript"
)

// Restore validates saved evidence and returns an observer for active or settled turns.
func Restore(ctx context.Context, obs tmux.ObservationContext, saved string, active bool) (tmux.Observer, error) {
	id := obs.ConversationID
	var accepted checkpoint
	if err := json.Unmarshal([]byte(saved), &accepted); err != nil {
		return nil, fmt.Errorf("decode saved Antigravity checkpoint: %w", err)
	}
	if accepted.ID != id || accepted.Offset <= 0 || accepted.Size < accepted.Offset || accepted.Transcript == "" {
		return nil, fmt.Errorf("invalid saved Antigravity checkpoint for conversation %q", id)
	}
	log, err := transcript.Open(obs.DataDir, id)
	if err != nil {
		return nil, err
	}
	if restoreErr := log.Restore(accepted.Offset, accepted.Size, accepted.Transcript); restoreErr != nil {
		return nil, restoreErr
	}
	row, found, err := status.ReadSummary(ctx, obs.DataDir, id)
	if err != nil {
		return nil, err
	}
	current := accepted
	if summaryErr := current.observeSummary(row, found); summaryErr != nil {
		return nil, summaryErr
	}
	if active {
		// Idle after a recorded Escape cannot establish that the interrupted command stopped the turn.
		accepted.Interrupted, accepted.TerminalBeforeInterrupt = false, false
		return &Observer{
			dataDir:     obs.DataDir,
			logPath:     obs.LogPath,
			previousIDs: nil,
			log:         log,
			checkpoint:  accepted,
		}, nil
	}
	return nil, log.CheckSettledTail(ctx, id)
}
