//go:build integration

package pi

import (
	_ "embed"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// queuePeer supplies the managed protocol and records every native prompt.
//
//go:embed queue.mjs
var queuePeer []byte

// PrepareQueue runs the shared client bridge against this case's private daemon.
func PrepareQueue(dir, client string) (any, error) {
	const config = `server: {port: 0, state_dir: state}
backends:
  root:
    type: pi
    bin: ./queue.mjs
    session_dir: %q
    env: {QUEUE_CLIENT: %q}
orchestrator:
  managed: {coding: {backend: root, instructions: Shared}}
`
	if err := os.WriteFile(filepath.Join(dir, "queue.mjs"), queuePeer, 0o700); err != nil {
		return nil, err
	}
	return map[string]string{"cwd": dir}, harness.WriteConfig(dir, fmt.Sprintf(config, dir, client))
}

// queueWriterPIDFile belongs to the peer that last received a Workbench prompt.
const queueWriterPIDFile = "queue-writer.pid"

// ObserveQueueWriter checks the PID of the last peer that received a Workbench prompt.
func ObserveQueueWriter(dir string) (any, error) {
	raw, err := os.ReadFile(filepath.Join(dir, queueWriterPIDFile))
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(raw))
	return map[string]any{"pid": string(raw), "gone": gone}, err
}

// QueueExtensions reads the native extension selection observed by the peer at startup.
func QueueExtensions(dir string) (any, error) {
	data, err := os.ReadFile(filepath.Join(dir, "queue-extensions.json"))
	return jsontext.Value(data), err
}

// QueueTools reads the native tool filter flags observed by the peer at startup.
func QueueTools(dir string) (any, error) {
	data, err := os.ReadFile(filepath.Join(dir, "queue-tools.json"))
	return jsontext.Value(data), err
}

// QueueWrites reads the ordered wire observations from the external peer.
func QueueWrites(dir string) (any, error) {
	data, err := os.ReadFile(filepath.Join(dir, "writes.json"))
	return jsontext.Value(data), err
}
