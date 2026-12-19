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

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/status"
)

// Observer jointly interprets an append-only transcript, SQLite status tables, and turn-scoped launch logs.
type Observer struct {
	dataDir     string              // dataDir is the Antigravity data directory root.
	logPath     string              // logPath is the per-launch diagnostic log path.
	previousIDs map[string]struct{} // previousIDs snapshots conversations existing before the first prompt.
	log         transcript          // log tracks the observed transcript_full.jsonl cursor and identity.
	checkpoint  checkpoint          // checkpoint holds accumulated durable turn state.
}

// Observer implements tmux.Observer.
var _ tmux.Observer = (*Observer)(nil)

// Context carries Antigravity data and launch-log paths for starting or restoring observation.
type Context struct {
	DataDir        string // DataDir is the absolute Antigravity data directory.
	ConversationID string // ConversationID identifies the conversation, or empty before creation.
	LogPath        string // LogPath is the per-launch diagnostic log path for failure enrichment.
}

// Begin captures a transcript, summary, and launch-log baseline before the driver can paste a prompt.
func Begin(ctx context.Context, obs Context, previous string) (tmux.Observer, error) {
	o := &Observer{
		dataDir:     obs.DataDir,
		logPath:     obs.LogPath,
		previousIDs: nil,
		log:         transcript{},
		checkpoint:  checkpoint{},
	}
	o.checkpoint.LogOffset = common.LogOffset(obs.LogPath)
	id := obs.ConversationID
	if id == "" {
		entries, err := os.ReadDir(filepath.Join(obs.DataDir, brainDir))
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
	log, err := openTranscript(obs.DataDir, id)
	if err != nil {
		return nil, err
	}
	if baseErr := log.baseline(minimum); baseErr != nil {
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
		log, err := openTranscript(o.dataDir, id)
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
	if err := o.log.scan(func(r recordBody, _ int64) bool {
		accepted = r.Type == userInput && r.Source == explicitInput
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
	drainedIdle := !o.checkpoint.Killed && row.Idle() && o.log.offset == o.log.size && !terminal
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
func (o *Observer) readProgress(progress *[]execution.Progress) (bool, error) {
	var terminal bool
	var recordErr error
	scanErr := o.log.scan(func(record recordBody, at int64) bool {
		if record.Type == userInput && record.Source == explicitInput {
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
	o.checkpoint.Offset, o.checkpoint.Size = o.log.offset, o.log.size
	o.checkpoint.Transcript = o.log.identity()
	data, err := json.Marshal(o.checkpoint)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity observation: %w", err)
	}
	return string(data), nil
}
