package pi

import (
	"context"

	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// handle owns the native process and the ordered reader for one conversation.
type handle struct {
	process    *proc.Process         // Spawned Pi RPC child process.
	readerDone chan struct{}         // Closed when readProtocol exits.
	transport  *submission.Transport // Correlated RPC command transport for the process.
	ops        operations            // Version-routed lifecycle operations for this handle.
}

// handle satisfies the execution AgentHandle contract.
var _ executionuc.AgentHandle = (*handle)(nil)

// launchHandle starts the Pi CLI and its protocol reader.
func launchHandle(
	ctx context.Context,
	snapshot launch.Snapshot,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
	ops operations,
) (*handle, error) {
	process, err := launch.StartProcess(ctx, snapshot, req, events, ops.buildArgs)
	if process == nil {
		return nil, err
	}
	return newHandle(ctx, process, req.Epoch, req.BackendID != "", events, ops), err
}

// newHandle wires a launched Pi process into its transport and starts its protocol reader.
func newHandle(
	ctx context.Context,
	process *proc.Process,
	epoch uint64,
	resumed bool,
	events chan<- executionuc.DriverEvent,
	ops operations,
) *handle {
	readerDone := make(chan struct{})
	h := &handle{
		process:    process,
		readerDone: readerDone,
		transport:  submission.NewTransport(process, readerDone, epoch, resumed, events),
		ops:        ops,
	}
	go h.readProtocol(ctx)
	return h
}

// ConfirmResume checks that the process hydrated the saved conversation before accepting input.
func (h *handle) ConfirmResume(ctx context.Context, req executionuc.LaunchRequest) error {
	return h.ops.confirmResume(ctx, h.transport, req)
}

// Submit sends one prompt after the actor commits the input attempt.
func (h *handle) Submit(ctx context.Context, input executionuc.Input, followUp bool) error {
	return h.ops.submit(ctx, h.transport, input, followUp)
}

// Interrupt drains the abort acknowledgment and the active run's final events in stream order.
func (h *handle) Interrupt(ctx context.Context) ([]executionuc.DriverEvent, error) {
	return h.ops.interrupt(ctx, h.transport)
}

// Close terminates and reaps this handle and joins its protocol reader.
func (h *handle) Close() error {
	err := h.process.Close()
	<-h.readerDone
	return err
}

// readProtocol keeps reading an idle handle for later commands or process exit.
func (h *handle) readProtocol(ctx context.Context) {
	defer close(h.readerDone)
	stream := submission.NewStream(h.ops.newSettlement())
	var readErr error
	for line, err := range common.StdoutLines(h.process.Output) {
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			readErr = err
			break
		}
		record, ok := framing.DecodeEnvelope(line)
		if !ok {
			continue
		}
		consumeErr := stream.Consume(ctx, h.transport, line, record, func(
			ctx context.Context,
			s *submission.Stream,
			rec framing.Envelope,
		) error {
			return h.ops.observeRecord(ctx, s, h.transport, rec)
		})
		if consumeErr != nil {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	h.transport.PublishLoss(ctx, readErr)
}
