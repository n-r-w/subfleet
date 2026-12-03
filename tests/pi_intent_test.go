//go:build integration

package tests

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"modernc.org/sqlite"
)

const (
	intentRequest     = "intent-check"         // intentRequest signals the peer from inside the SQLite trigger.
	intentReply       = "intent-ready"         // intentReply acknowledges readiness to drain stdin.
	intentSQLFunction = "fixture_arm_pi_input" // intentSQLFunction belongs only to the fixture database connection.
	intentReady       = "ready\n"              // intentReady is the complete acknowledgment from the test peer.
	intentTimeout     = 2 * time.Second        // intentTimeout bounds the handshake if a regression prevents peer startup.
)

// registerPiIntentCheck installs the fixture function before any in-process daemon opens SQLite.
var registerPiIntentCheck = sync.OnceValue(func() error {
	return sqlite.RegisterScalarFunction(intentSQLFunction, 1, armPiInput)
})

// preparePiIntent creates the private request/reply FIFOs for the in-process SQLite trigger case.
func preparePiIntent(_ context.Context, h *harness, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	if *builtDaemon != "" {
		h.t.Skip("input-intent probe requires the test-only SQLite function")
	}
	for _, name := range []string{intentRequest, intentReply} {
		if err := syscall.Mkfifo(filepath.Join(in.CWD, name), 0o600); err != nil {
			return nil, err
		}
	}
	return struct{}{}, nil
}

// armPiInput waits for the peer to be ready to drain stdin before the intent trigger aborts.
func armPiInput(_ *sqlite.FunctionContext, args []driver.Value) (_ driver.Value, err error) {
	cwd, ok := args[0].(string)
	if !ok {
		return nil, errors.New("fixture input inspection requires a working directory")
	}
	request, err := openIntentFIFO(cwd, intentRequest)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, request.Close()) }()
	reply, err := openIntentFIFO(cwd, intentReply)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, reply.Close()) }()
	const inspect = "inspect\n"
	if _, err = io.WriteString(request, inspect); err != nil {
		return nil, fmt.Errorf("request fixture stdin drain: %w", err)
	}
	var buf [len(intentReady)]byte
	if _, err = io.ReadFull(reply, buf[:]); err != nil {
		return nil, fmt.Errorf("await fixture stdin readiness: %w", err)
	}
	if string(buf[:]) != intentReady {
		return nil, fmt.Errorf("unexpected fixture stdin readiness reply: %q", buf)
	}
	return int64(1), nil
}

// openIntentFIFO opens both ends locally so open order cannot block and I/O has a deadline.
func openIntentFIFO(cwd, name string) (*os.File, error) {
	fifo, err := os.OpenFile(filepath.Join(cwd, name), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if deadlineErr := fifo.SetDeadline(time.Now().Add(intentTimeout)); deadlineErr != nil {
		return nil, errors.Join(deadlineErr, fifo.Close())
	}
	return fifo, nil
}
