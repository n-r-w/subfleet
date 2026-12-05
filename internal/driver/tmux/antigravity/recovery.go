package antigravity

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
)

// Restore validates saved evidence, returning an observer for an accepted active turn or nil for a settled turn.
func (Profile) Restore(ctx context.Context, dataDir, id, saved string, active bool) (tmux.Observer, error) {
	var accepted checkpoint
	if err := json.Unmarshal([]byte(saved), &accepted); err != nil {
		return nil, fmt.Errorf("decode saved Antigravity checkpoint: %w", err)
	}
	if accepted.ID != id || accepted.Offset <= 0 || accepted.Size < accepted.Offset || accepted.Transcript == "" {
		return nil, fmt.Errorf("invalid saved Antigravity checkpoint for conversation %q", id)
	}
	log, err := newTranscript(dataDir, id)
	if err != nil {
		return nil, err
	}
	if restoreErr := log.restore(accepted); restoreErr != nil {
		return nil, restoreErr
	}
	row, found, err := readSummary(ctx, dataDir, id)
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
		return &observer{
			dataDir:     dataDir,
			previousIDs: nil,
			log:         log,
			checkpoint:  accepted,
		}, nil
	}
	return nil, log.checkSettledTail(ctx, id)
}

// restore opens the original journal at the last committed, complete record boundary.
func (t *transcript) restore(saved checkpoint) (err error) {
	t.offset, t.size = saved.Offset, saved.Size
	file, err := t.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if t.identity() != saved.Transcript {
		return fmt.Errorf("native Antigravity transcript was replaced: %s", t.path)
	}
	var end [1]byte
	if _, readErr := file.ReadAt(end[:], saved.Offset-1); readErr != nil {
		return fmt.Errorf("read Antigravity transcript checkpoint: %w", readErr)
	}
	if end[0] != '\n' {
		return fmt.Errorf("saved Antigravity checkpoint is not a record boundary: %s byte %d", t.path, saved.Offset)
	}
	return nil
}

// checkSettledTail rejects new native input that the settled conversation did not authorize.
func (t *transcript) checkSettledTail(ctx context.Context, id string) error {
	var cause error
	err := t.scan(func(record recordBody, _ int64) bool {
		if cause = ctx.Err(); cause != nil {
			return false
		}
		if record.Type == userInput && record.Source == explicit {
			cause = fmt.Errorf("unexpected explicit input after settled Antigravity conversation %q", id)
			return false
		}
		return true
	})
	return errors.Join(err, cause)
}
