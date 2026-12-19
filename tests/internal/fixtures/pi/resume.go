//go:build integration

package pi

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"

	"modernc.org/sqlite"
)

// SQLite function and FIFO names synchronizing the cold-resume interleaving test.
const (
	resumeSQLFunction = "fixture_wait_for_resume"
	workflowReading   = "workflow-reading"
	workflowResume    = "workflow-resume"
)

// waitForResume gates the cold workflow's read snapshot without taking a writer lock.
// The real Pi version or get_state request selects which side of launch_bound can commit first.
func waitForResume(_ *sqlite.FunctionContext, args []driver.Value) (_ driver.Value, err error) {
	cwd, ok := args[0].(string)
	if !ok {
		return nil, errors.New("workflow gate requires a working directory")
	}
	ready, err := openFixtureFIFO(cwd, workflowReading)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, ready.Close()) }()
	resume, err := openFixtureFIFO(cwd, workflowResume)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, resume.Close()) }()
	if _, err = io.WriteString(ready, "1"); err != nil {
		return nil, err
	}
	var signal [1]byte
	_, err = io.ReadFull(resume, signal[:])
	return int64(1), err
}

// AwaitWorkflowRead waits for the cold delegated caller to reach the gated run read.
func (*Fixture) AwaitWorkflowRead(_ context.Context, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	ready, err := openFixtureFIFO(in.CWD, workflowReading)
	if err != nil {
		return nil, err
	}
	var signal [1]byte
	_, err = io.ReadFull(ready, signal[:])
	return nil, errors.Join(err, ready.Close())
}
