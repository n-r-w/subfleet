package pi

import (
	"context"
	"sync/atomic"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// handle owns the native process and the ordered reader for one conversation.
type handle struct {
	process    *common.Process
	readerDone chan struct{}
	pending    atomic.Pointer[rpcCall]
	epoch      uint64
	events     chan<- session.DriverEvent
}

var _ session.AgentHandle = (*handle)(nil)

// AttachHint reports that a pipe-based conversation has no terminal target.
func (*handle) AttachHint() state.AttachHint { return state.AttachHint{} }

// startProcess launches the Pi CLI and starts its protocol reader.
func startProcess(
	ctx context.Context,
	snapshot launchSnapshot,
	req session.LaunchRequest,
	args []string,
	events chan<- session.DriverEvent,
) (*handle, error) {
	const name, protocol = "Pi", "RPC"
	process, err := common.StartProcess(ctx, name, protocol, snapshot.Executable, req.PhysicalCWD, args, snapshot.Env,
		common.AgentEnv(req.Agent, req.ID, req.Depth))
	if process == nil {
		return nil, err
	}
	h := &handle{
		process:    process,
		readerDone: make(chan struct{}),
		pending:    atomic.Pointer[rpcCall]{},
		epoch:      req.Epoch,
		events:     events,
	}
	go h.readProtocol(ctx)
	return h, err
}

// Close terminates and reaps this handle and joins its protocol reader.
func (h *handle) Close() error {
	err := h.process.Close()
	<-h.readerDone
	return err
}
