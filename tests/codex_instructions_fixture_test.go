//go:build integration

package tests

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	codexInstructionFile = "codex-role.txt"           // codexInstructionFile is the private authored role file.
	codexInstructionWire = "codex-instructions.jsonl" // codexInstructionWire records acquisition requests across launches.
)

// setCodexInstructions changes only the test-owned instruction file selected by the test role.
func setCodexInstructions(_ context.Context, h *harness, in struct {
	Text string `json:"text"`
},
) (any, error) {
	return nil, os.WriteFile(filepath.Join(h.dir, codexInstructionFile), []byte(in.Text), 0o600)
}

// codexRecordInstructions records the actual developerInstructions field before the peer answers.
func codexRecordInstructions(t *testing.T, method string, value any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"method": method, "instructions": value})
	require.NoError(t, err)
	file, err := os.OpenFile(codexInstructionWire, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = file.Write(append(data, '\n'))
	require.NoError(t, errors.Join(err, file.Close()))
}

// readCodexInstructions returns acquisition arguments exactly as the test-owned peer received them.
func readCodexInstructions(_ context.Context, _ *harness, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	data, err := os.ReadFile(filepath.Join(in.CWD, codexInstructionWire))
	if err != nil {
		return nil, err
	}
	var records []map[string]any
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		var record map[string]any
		if decodeErr := json.Unmarshal([]byte(line), &record); decodeErr != nil {
			return nil, decodeErr
		}
		records = append(records, record)
	}
	return map[string]any{"requests": records}, nil
}
