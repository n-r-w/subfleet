// Package observation tracks Antigravity turn execution using full JSONL transcripts and SQLite summaries.
package observation

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux/antigravity/status"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux/antigravity/transcript"
)

// Observer jointly interprets an append-only transcript and the exact native status row.
type Observer struct {
	dataDir     string
	previousIDs map[string]struct{}
	log         transcript.Transcript
	checkpoint  checkpoint
}

var _ tmux.Observer = (*Observer)(nil)

// Begin captures a transcript and summary baseline before the driver can paste a prompt.
func Begin(ctx context.Context, dataDir, id, previous string) (tmux.Observer, error) {
	o := &Observer{
		dataDir:     dataDir,
		previousIDs: nil,
		log:         transcript.Transcript{},
		checkpoint:  checkpoint{},
	}
	if id == "" {
		entries, err := os.ReadDir(filepath.Join(dataDir, transcript.BrainDir))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("capture prior Antigravity conversations: %w", err)
		}
		o.previousIDs = make(map[string]struct{}, len(entries))
		for _, entry := range entries {
			o.previousIDs[entry.Name()] = struct{}{}
		}
		return o, nil
	}
	var minimum int64
	if previous != "" {
		var saved checkpoint
		if err := json.Unmarshal([]byte(previous), &saved); err != nil {
			return nil, fmt.Errorf("decode previous Antigravity observation: %w", err)
		}
		if saved.ID != id || saved.Offset <= 0 || saved.Size < saved.Offset {
			return nil, fmt.Errorf("invalid previous Antigravity checkpoint for conversation %q", id)
		}
		minimum = saved.Size
	}
	log, err := transcript.Open(dataDir, id)
	if err != nil {
		return nil, err
	}
	if baseErr := log.Baseline(minimum); baseErr != nil {
		return nil, baseErr
	}
	row, found, err := status.ReadSummary(ctx, dataDir, id)
	if err != nil {
		return nil, err
	}
	o.log, o.checkpoint.ID, o.checkpoint.Summary = log, id, mo.TupleToOption(row, found)
	return o, nil
}

// Acknowledge requires a complete explicit input at or beyond the baseline for this pane's conversation.
func (o *Observer) Acknowledge(ctx context.Context, id string) (string, error) {
	if o.checkpoint.ID == "" {
		if _, existing := o.previousIDs[id]; existing {
			return "", fmt.Errorf(
				"cannot attribute input to previously existing Antigravity conversation %q without a baseline",
				id,
			)
		}
		log, err := transcript.Open(o.dataDir, id)
		if err != nil {
			return "", err
		}
		o.log, o.checkpoint.ID = log, id
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	accepted := false
	if err := o.log.Scan(func(r transcript.RecordBody, _ int64) bool {
		accepted = r.Type == transcript.UserInput && r.Source == transcript.Explicit
		return !accepted
	}); err != nil {
		return "", err
	}
	if !accepted {
		return "", nil
	}
	return o.encodeCheckpoint()
}

// Observe reports a terminal result only when native status and drained attributable records agree.
func (o *Observer) Observe(ctx context.Context, interrupted bool) (tmux.Observation, error) {
	var sample tmux.Observation
	if err := ctx.Err(); err != nil {
		return sample, err
	}
	if interrupted && !o.checkpoint.Interrupted {
		o.checkpoint.TerminalBeforeInterrupt = o.checkpoint.Answer != "" || o.checkpoint.Error != ""
		o.checkpoint.Interrupted = true
	}
	if _, err := o.readProgress(&sample.Progress); err != nil {
		return tmux.Observation{}, err
	}
	row, found, err := status.ReadSummary(ctx, o.dataDir, o.checkpoint.ID)
	if err != nil {
		return sample, err
	}
	if summaryErr := o.checkpoint.observeSummary(row, found); summaryErr != nil {
		return sample, summaryErr
	}
	if found && (row.Idle() || o.checkpoint.Killed) {
		terminal, drainErr := o.readProgress(&sample.Progress)
		if drainErr != nil {
			return tmux.Observation{}, drainErr
		}
		sample.Idle = row.Idle() && o.log.Offset() == o.log.Size() && !terminal
		sample.Result = o.checkpoint.settle(sample.Idle)
	}
	sample.Checkpoint, err = o.encodeCheckpoint()
	return sample, err
}

// readProgress rejects a second explicit input that the handle cannot attribute to this turn.
func (o *Observer) readProgress(progress *[]state.Progress) (bool, error) {
	var terminal bool
	var recordErr error
	scanErr := o.log.Scan(func(record transcript.RecordBody, at int64) bool {
		if record.Type == transcript.UserInput && record.Source == transcript.Explicit {
			recordErr = fmt.Errorf("unexpected explicit input in Antigravity conversation %q", o.checkpoint.ID)
			return false
		}
		var end bool
		end, recordErr = o.checkpoint.applyRecord(record, at, progress)
		terminal = terminal || end
		return recordErr == nil
	})
	return terminal, errors.Join(scanErr, recordErr)
}

// encodeCheckpoint serializes the latest verified native offset and status.
func (o *Observer) encodeCheckpoint() (string, error) {
	o.checkpoint.Offset, o.checkpoint.Size = o.log.Offset(), o.log.Size()
	o.checkpoint.Transcript = o.log.Identity()
	data, err := json.Marshal(o.checkpoint)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity observation: %w", err)
	}
	return string(data), nil
}
