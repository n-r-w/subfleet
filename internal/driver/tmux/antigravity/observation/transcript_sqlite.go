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

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/driver/tmux"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/status"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/transcript"
)

// Observer jointly interprets an append-only transcript, SQLite status tables, and turn-scoped launch logs.
type Observer struct {
	dataDir     string
	logPath     string
	previousIDs map[string]struct{}
	log         transcript.Transcript
	checkpoint  checkpoint
}

var _ tmux.Observer = (*Observer)(nil)

// Context carries Antigravity data and launch-log paths for starting or restoring observation.
type Context struct {
	DataDir        string
	ConversationID string
	LogPath        string
}

// Begin captures a transcript, summary, and launch-log baseline before the driver can paste a prompt.
func Begin(ctx context.Context, obs Context, previous string) (tmux.Observer, error) {
	o := &Observer{
		dataDir:     obs.DataDir,
		logPath:     obs.LogPath,
		previousIDs: nil,
		log:         transcript.Transcript{},
		checkpoint:  checkpoint{},
	}
	o.checkpoint.LogOffset = common.LogOffset(obs.LogPath)
	id := obs.ConversationID
	if id == "" {
		entries, err := os.ReadDir(filepath.Join(obs.DataDir, transcript.BrainDir))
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
	log, err := transcript.Open(obs.DataDir, id)
	if err != nil {
		return nil, err
	}
	if baseErr := log.Baseline(minimum); baseErr != nil {
		return nil, baseErr
	}
	row, found, err := status.ReadSummary(ctx, obs.DataDir, id)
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
	var ackStep *int64
	if err := o.log.Scan(func(r transcript.RecordBody, _ int64) bool {
		accepted = r.Type == transcript.UserInput && r.Source == transcript.Explicit
		if accepted {
			ackStep = r.StepIndex
		}
		return !accepted
	}); err != nil {
		return "", err
	}
	if !accepted {
		return "", nil
	}
	o.checkpoint.recordStep(ackStep)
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
		if settleErr := o.observeIdle(ctx, row, &sample); settleErr != nil {
			return tmux.Observation{}, settleErr
		}
	}
	sample.Checkpoint, err = o.encodeCheckpoint()
	return sample, err
}

// observeIdle drains attributable records, checks native database terminal errors, and computes settlement.
func (o *Observer) observeIdle(ctx context.Context, row status.Summary, sample *tmux.Observation) error {
	terminal, drainErr := o.readProgress(&sample.Progress)
	if drainErr != nil {
		return drainErr
	}
	drainedIdle := !o.checkpoint.Killed && row.Idle() && o.log.Offset() == o.log.Size() && !terminal
	dbErr := mo.None[status.TerminalError]()
	if o.shouldCheckTerminalDBError(drainedIdle) {
		termErr, hasErr, readErr := status.ReadTerminalError(
			ctx, o.dataDir, o.checkpoint.ID, *o.checkpoint.LastStep,
		)
		if readErr != nil {
			return readErr
		}
		if hasErr {
			o.checkpoint.applyTerminalError(termErr)
			dbErr = mo.Some(termErr)
		}
	}
	sample.Idle = drainedIdle
	candidate := o.checkpoint.settle(sample.Idle)
	if res, settled := candidate.Get(); settled && res.Failure != nil {
		if err := o.finalizeFailure(ctx, &res, dbErr); err != nil {
			return err
		}
		candidate = mo.Some(res)
	}
	sample.Result = candidate
	return nil
}

// shouldCheckTerminalDBError reports whether a drained idle turn should check for a newer terminal DB error.
func (o *Observer) shouldCheckTerminalDBError(drainedIdle bool) bool {
	if !drainedIdle || o.checkpoint.LastStep == nil {
		return false
	}
	return !o.checkpoint.Interrupted || o.checkpoint.TerminalBeforeInterrupt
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
