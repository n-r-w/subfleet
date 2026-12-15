package antigravity

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
)

const (
	// checkpointType is the JSONL record type written by Antigravity on context compaction.
	checkpointType = "CHECKPOINT"
)

// checkpointRecord decodes only the fields needed to identify a compaction checkpoint.
type checkpointRecord struct {
	Type      string `json:"type"`
	StepIndex *int64 `json:"step_index"`
}

// latestCheckpointStep scans a JSONL transcript for the latest CHECKPOINT record.
// When step_index is absent, the 1-based line number is used as a fallback.
func latestCheckpointStep(path string) (maxStep int64, found bool, err error) {
	//nolint:gosec // path is supplied by Antigravity's PreInvocation hook payload.
	f, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = f.Close() }()

	marker := []byte(`"` + checkpointType + `"`)
	reader := bufio.NewReader(f)
	var lineNum int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			lineNum++
			if step, ok := parseCheckpointLine(line, lineNum, marker); ok && (!found || step > maxStep) {
				maxStep = step
				found = true
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return 0, false, readErr
		}
	}
	return maxStep, found, nil
}

// parseCheckpointLine extracts the checkpoint step index or falls back to lineNum.
func parseCheckpointLine(line []byte, lineNum int64, marker []byte) (int64, bool) {
	if !bytes.Contains(line, marker) {
		return 0, false
	}
	var rec checkpointRecord
	if err := json.Unmarshal(line, &rec); err != nil || rec.Type != checkpointType {
		return 0, false
	}
	if rec.StepIndex != nil {
		return *rec.StepIndex, true
	}
	return lineNum, true
}
