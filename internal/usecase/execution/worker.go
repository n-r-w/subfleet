package execution

import (
	"context"
	"fmt"
)

// workerResult returns serialized submission or release I/O to the actor.
type workerResult struct {
	attemptID int64         // Attempt ID of the completed job.
	epoch     uint64        // Handle generation epoch when the job was dispatched.
	handle    AgentHandle   // Newly launched handle, if submission opened one.
	released  bool          // True for handle release jobs rather than submissions.
	drained   []DriverEvent // Final events drained during an explicit interrupt.
	err       error         // Submission or interrupt error.
	closeErr  error         // Handle or retained-resource close error.
}

// runWorker executes one I/O job at a time until the actor retires.
func runWorker(jobs <-chan func() workerResult, results chan<- workerResult, done chan<- struct{}) {
	defer close(done)
	for job := range jobs {
		results <- job()
	}
}

// submitWork optionally reopens the saved conversation before submitting exactly once.
func submitWork(
	handleCtx, submitCtx context.Context,
	handle AgentHandle,
	adapter Driver,
	saved SavedLaunch,
	cmd command,
	attemptID int64,
	workflows WorkflowSupport,
	delegatedMemory func(context.Context, string) (string, error),
	events chan<- DriverEvent,
) workerResult {
	result := workerResult{
		attemptID: attemptID,
		epoch:     saved.Request.Epoch,
		handle:    nil,
		released:  false,
		drained:   nil,
		err:       nil,
		closeErr:  nil,
	}
	input, err := buildSubmissionInput(submitCtx, saved, cmd, attemptID, workflows, delegatedMemory)
	if err != nil {
		result.err = err
		return result
	}
	if ctxErr := submitCtx.Err(); ctxErr != nil {
		result.err = ctxErr
		return result
	}
	if handle != nil {
		result.err = handle.Submit(submitCtx, input, true)
		return result
	}
	saved.Request.AttemptID = attemptID
	prepared, err := prepareContinuation(submitCtx, adapter, saved, events)
	if err != nil {
		result.err = err
		return result
	}
	result.handle, result.err = adapter.Launch(handleCtx, prepared, saved.Request, events)
	if result.err != nil {
		return result
	}
	if saved.Request.BackendID != "" && submitCtx.Err() == nil {
		result.err = result.handle.ConfirmResume(submitCtx, saved.Request)
		if result.err != nil {
			return result
		}
	}
	if result.err = submitCtx.Err(); result.err == nil {
		result.err = result.handle.Submit(submitCtx, input, false)
	}
	return result
}

// buildSubmissionInput assembles the prompt and any workflow or initial memory guidance for one turn.
func buildSubmissionInput(
	ctx context.Context,
	saved SavedLaunch,
	cmd command,
	attemptID int64,
	workflows WorkflowSupport,
	delegatedMemory func(context.Context, string) (string, error),
) (Input, error) {
	input := Input{
		Trailing:  nil,
		AttemptID: attemptID,
		Images:    nil,
		Text:      cmd.prompt,
		Frozen:    "",
		Context:   "",
	}
	if cmd.kind == sendCommand || cmd.assignment.IsSome() {
		guidance, err := workflows.Guidance(ctx, saved.Request.ID, saved.origin(), cmd.assignment)
		if err != nil {
			return Input{}, RefusalError{Cause: fmt.Errorf("read workflow guidance: %w", err)}
		}
		input.Context = guidance
	}
	if cmd.kind == startCommand && delegatedMemory != nil {
		memoryHint, err := delegatedMemory(ctx, saved.Request.ID)
		if err != nil {
			return Input{}, RefusalError{Cause: fmt.Errorf("read memory guidance: %w", err)}
		}
		if memoryHint != "" {
			input.Context = memoryHint + "\n\n" + input.Context
		}
	}
	return input, nil
}

// prepareContinuation durably binds a resumed installation before any launch.
func prepareContinuation(
	ctx context.Context, adapter Driver, saved SavedLaunch, events chan<- DriverEvent,
) (PreparedLaunch, error) {
	if saved.Request.BackendID == "" {
		return saved.Prepared, ctx.Err()
	}
	prepared, err := adapter.PrepareResume(ctx, saved.Prepared, saved.Request.PhysicalCWD)
	if err != nil {
		return PreparedLaunch{}, fmt.Errorf("prepare continuation: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return PreparedLaunch{}, ctxErr
	}
	binding := NewLaunchBoundEvent(saved.Request.Epoch, prepared).ForAttempt(saved.Request.AttemptID)
	if bindErr := binding.Publish(ctx, events); bindErr != nil {
		return PreparedLaunch{}, bindErr
	}
	return prepared, ctx.Err()
}
