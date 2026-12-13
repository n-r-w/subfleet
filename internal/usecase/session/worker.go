package session

import (
	"context"
	"fmt"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// workerResult returns serialized submission or release I/O to the actor.
type workerResult struct {
	epoch    uint64
	handle   AgentHandle
	released bool
	drained  []DriverEvent
	err      error
	closeErr error
}

// runWorker executes one I/O job at a time until the actor retires.
func runWorker(jobs <-chan func() workerResult, results chan<- workerResult, done chan<- struct{}) {
	defer close(done)
	for job := range jobs {
		results <- job()
	}
}

// Input keeps task context separate until the backend recognizes native commands.
type Input struct {
	Text    string
	Context string
}

// Message composes the wire text for an ordinary task and its native echo.
func (in Input) Message(command bool) string {
	if command {
		return in.Text
	}
	return in.Context + in.Text
}

// submitWork optionally reopens the saved conversation before submitting exactly once.
func submitWork(
	handleCtx, submitCtx context.Context,
	handle AgentHandle,
	adapter Driver,
	saved SavedLaunch,
	cmd command,
	workflows WorkflowGuidance,
	events chan<- DriverEvent,
) workerResult {
	result := workerResult{
		epoch:    saved.Request.Epoch,
		handle:   handle,
		released: false,
		drained:  nil,
		err:      nil,
		closeErr: nil,
	}
	const proofPrefix = "Subfleet session_token=%s | "
	input := Input{
		Text:    cmd.prompt,
		Context: fmt.Sprintf(proofPrefix, saved.SessionToken),
	}
	if cmd.kind == sendCommand {
		guidance, err := workflows.FollowUp(submitCtx, saved.Request.ID, state.Origin{
			Initiator:    saved.Initiator,
			PhysicalCWD:  saved.Request.PhysicalCWD,
			GitCommonDir: saved.GitCommonDir,
			CWD:          "",
		})
		if err != nil {
			result.err = RefusalError{Cause: fmt.Errorf("read workflow guidance: %w", err)}
			return result
		}
		input.Context += guidance
	}
	if handle != nil {
		result.err = handle.Submit(submitCtx, input, true)
		return result
	}
	prepared := saved.Prepared
	if saved.Request.BackendID != "" {
		var err error
		prepared, err = adapter.PrepareResume(submitCtx, prepared, saved.Request.PhysicalCWD)
		if err != nil {
			result.err = fmt.Errorf("prepare continuation: %w", err)
			return result
		}
		if bindErr := NewLaunchBoundEvent(saved.Request.Epoch, prepared).Publish(submitCtx, events); bindErr != nil {
			result.err = bindErr
			return result
		}
	}
	if err := submitCtx.Err(); err != nil {
		result.err = err
		return result
	}
	result.handle, result.err = adapter.Launch(handleCtx, prepared, saved.Request, events)
	if result.err == nil && saved.Request.BackendID != "" {
		result.err = result.handle.ConfirmResume(submitCtx, saved.Request)
	}
	if result.err == nil {
		result.err = result.handle.Submit(submitCtx, input, false)
	}
	return result
}
