package antigravity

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
)

// checkpoint is the durable native evidence belonging to the accepted turn.
type checkpoint struct {
	ID                      string             `json:"conversation_id"`
	Transcript              string             `json:"transcript_identity"`
	Offset                  int64              `json:"offset"`
	Size                    int64              `json:"size"`
	Summary                 mo.Option[summary] `json:"summary"`
	Progressed              bool               `json:"progressed"`
	Killed                  bool               `json:"killed"`
	Interrupted             bool               `json:"interrupted"`
	TerminalBeforeInterrupt bool               `json:"terminal_before_interrupt,omitempty"`
	Answer                  string             `json:"answer,omitempty"`
	Error                   string             `json:"error,omitempty"`
	Calls                   []string           `json:"pending_calls,omitempty"`
}

// observer jointly interprets an append-only transcript and the exact native status row.
type observer struct {
	dataDir     string
	previousIDs map[string]struct{}
	log         transcript
	checkpoint  checkpoint
}

var _ tmux.Observer = (*observer)(nil)

// Begin captures a transcript and summary baseline before the driver can paste a prompt.
func (Profile) Begin(ctx context.Context, dataDir, id, previous string) (tmux.Observer, error) {
	o := &observer{
		dataDir:     dataDir,
		previousIDs: nil,
		log:         transcript{},
		checkpoint:  checkpoint{},
	}
	if id == "" {
		entries, err := os.ReadDir(filepath.Join(dataDir, brainDir))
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
	log, err := newTranscript(dataDir, id)
	if err != nil {
		return nil, err
	}
	if baseErr := log.baseline(minimum); baseErr != nil {
		return nil, baseErr
	}
	row, found, err := readSummary(ctx, dataDir, id)
	if err != nil {
		return nil, err
	}
	o.log, o.checkpoint.ID, o.checkpoint.Summary = log, id, mo.TupleToOption(row, found)
	return o, nil
}

// Acknowledge requires a complete explicit input at or beyond the baseline for this pane's conversation.
func (o *observer) Acknowledge(ctx context.Context, id string) (string, error) {
	if o.checkpoint.ID == "" {
		if _, existing := o.previousIDs[id]; existing {
			return "", fmt.Errorf(
				"cannot attribute input to previously existing Antigravity conversation %q without a baseline",
				id,
			)
		}
		log, err := newTranscript(o.dataDir, id)
		if err != nil {
			return "", err
		}
		o.log, o.checkpoint.ID = log, id
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	accepted := false
	if err := o.log.scan(func(r recordBody, _ int64) bool {
		accepted = r.Type == userInput && r.Source == explicit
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
func (o *observer) Observe(ctx context.Context, interrupted bool) (tmux.Observation, error) {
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
	row, found, err := readSummary(ctx, o.dataDir, o.checkpoint.ID)
	if err != nil {
		return sample, err
	}
	if summaryErr := o.checkpoint.observeSummary(row, found); summaryErr != nil {
		return sample, summaryErr
	}
	if found && (row.idle() || o.checkpoint.Killed) {
		terminal, drainErr := o.readProgress(&sample.Progress)
		if drainErr != nil {
			return tmux.Observation{}, drainErr
		}
		sample.Idle = row.idle() && o.log.offset == o.log.size && !terminal
		sample.Result = o.checkpoint.settle(sample.Idle)
	}
	sample.Checkpoint, err = o.encodeCheckpoint()
	return sample, err
}

// readProgress rejects a second explicit input that the handle cannot attribute to this turn.
func (o *observer) readProgress(progress *[]state.Progress) (bool, error) {
	var terminal bool
	var recordErr error
	scanErr := o.log.scan(func(record recordBody, at int64) bool {
		if record.Type == userInput && record.Source == explicit {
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

// observeSummary records only progress after the pre-input sample and rejects regressing evidence.
func (c *checkpoint) observeSummary(row summary, found bool) error {
	prior, known := c.Summary.Get()
	if !found {
		if known {
			return fmt.Errorf("native Antigravity conversation %q summary disappeared", c.ID)
		}
		return nil
	}
	if known && row.StepCount < prior.StepCount {
		return fmt.Errorf(
			"native Antigravity conversation %q step count shrank from %d to %d",
			c.ID,
			prior.StepCount,
			row.StepCount,
		)
	}
	c.Progressed = c.Progressed || !known || row.StepCount > prior.StepCount || row.busy() && !prior.busy()
	c.Killed = c.Killed || row.Killed > 0 && prior.Killed == 0
	c.Summary = mo.Some(row)
	return nil
}

// settle separates native failure and interruption from a confirmed answer.
func (c *checkpoint) settle(idle bool) mo.Option[tmux.Result] {
	if c.Killed {
		detail := c.Error
		if detail == "" {
			detail = "Antigravity marked the conversation as killed"
		}
		return mo.Some(tmux.Result{
			Failure:  errors.New(detail),
			Response: "",
			Stopped:  false,
		})
	}
	if !idle {
		return mo.None[tmux.Result]()
	}
	if c.Interrupted && !c.TerminalBeforeInterrupt {
		return mo.TupleToOption(tmux.Result{
			Failure:  nil,
			Response: "",
			Stopped:  true,
		}, c.Progressed)
	}
	// The attributed terminal record and a fresh full-idle sample are sufficient for natural settlement.
	if c.Error != "" {
		return mo.Some(tmux.Result{
			Failure:  errors.New(c.Error),
			Response: "",
			Stopped:  false,
		})
	}
	return mo.TupleToOption(tmux.Result{
		Failure:  nil,
		Response: c.Answer,
		Stopped:  false,
	}, c.Answer != "")
}

// encodeCheckpoint serializes the latest verified native offset and status.
func (o *observer) encodeCheckpoint() (string, error) {
	o.checkpoint.Offset, o.checkpoint.Size = o.log.offset, o.log.size
	o.checkpoint.Transcript = o.log.identity()
	data, err := json.Marshal(o.checkpoint)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity observation: %w", err)
	}
	return string(data), nil
}
