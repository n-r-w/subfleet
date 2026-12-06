package status

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	conversationsDir = "conversations" // conversationsDir holds per-conversation Antigravity SQLite databases.

	errorStepType  = 17 // errorStepType identifies an Antigravity ERROR_MESSAGE step row.
	doneStepStatus = 3  // doneStepStatus identifies a completed native step row.

	wireVarint  = 0 // wireVarint is the protobuf varint wire type.
	wireFixed64 = 1 // wireFixed64 is the protobuf 64-bit wire type.
	wireBytes   = 2 // wireBytes is the protobuf length-delimited wire type.
	wireFixed32 = 5 // wireFixed32 is the protobuf 32-bit wire type.

	wireTypeBits = 3   // wireTypeBits is the bit width of the protobuf wire type tag suffix.
	wireTypeMask = 0x7 // wireTypeMask masks the low wire type bits of a protobuf field tag.

	stepErrorMessageField  = 24 // stepErrorMessageField holds the nested ErrorMessage payload inside a step.
	errorBodyField         = 3  // errorBodyField holds the nested error details message inside ErrorMessage.
	terminalErrorFlagField = 5  // terminalErrorFlagField marks a terminal turn-ending error step.
	errorShortField        = 1  // errorShortField holds the short error text inside the nested error details.
	errorFullField         = 2  // errorFullField holds the full error text inside the nested error details.
	errorUserField         = 9  // errorUserField holds the user-facing error text inside the nested error details.
)

// TerminalError holds a native conversation error step that ended a turn without a transcript record.
type TerminalError struct {
	StepIndex int64
	Message   string
}

// ReadTerminalError inspects the latest conversation step when a terminal error was omitted from the JSONL journal.
func ReadTerminalError(ctx context.Context, dataDir, id string, afterStep int64) (TerminalError, bool, error) {
	if id == "" || strings.ContainsAny(id, `/\`) {
		return TerminalError{}, false, fmt.Errorf("invalid Antigravity conversation ID %q", id)
	}
	path := filepath.Join(dataDir, conversationsDir, id+".db")
	if exists, err := fileExists(path); err != nil || !exists {
		return TerminalError{}, false, err
	}
	wal, err := walPresent(path)
	if err != nil {
		return TerminalError{}, false, err
	}
	result, found, err := queryTerminalError(ctx, path, id, afterStep, wal)
	if wal || err != nil {
		return result, found, err
	}
	// If the writer opened a WAL while reading, the immutable sample may be stale.
	if nowLive, checkErr := walPresent(path); nowLive || checkErr != nil {
		if checkErr != nil {
			return TerminalError{}, false, checkErr
		}
		return queryTerminalError(ctx, path, id, afterStep, true)
	}
	return result, found, nil
}

// queryTerminalError reads the latest step row from one native conversation database without creating files.
func queryTerminalError(
	ctx context.Context, path, id string, afterStep int64, live bool,
) (_ TerminalError, _ bool, err error) {
	db, err := openReadOnly(path, live)
	if err != nil {
		return TerminalError{}, false, fmt.Errorf("open Antigravity conversation %q database: %w", id, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	const selectLatest = `SELECT idx, step_type, status,
 CASE WHEN idx > ? AND step_type = ? AND status = ? THEN step_payload ELSE NULL END
 FROM steps ORDER BY idx DESC LIMIT 1`
	var idx int64
	var stepType, stepStatus int
	var payload []byte
	err = db.QueryRowContext(ctx, selectLatest, afterStep, errorStepType, doneStepStatus).
		Scan(&idx, &stepType, &stepStatus, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return TerminalError{}, false, nil
	}
	if err != nil {
		return TerminalError{}, false, fmt.Errorf("read Antigravity conversation %q latest step: %w", id, err)
	}
	if idx <= afterStep || stepType != errorStepType || stepStatus != doneStepStatus {
		return TerminalError{}, false, nil
	}
	message, ok := decodeTerminalError(payload)
	if !ok {
		return TerminalError{}, false, nil
	}
	return TerminalError{
		StepIndex: idx,
		Message:   message,
	}, true, nil
}

// decodeTerminalError extracts a terminal turn-failure message from a native ERROR_MESSAGE protobuf payload.
func decodeTerminalError(payload []byte) (string, bool) {
	errMsg, found := findProtoBytes(payload, stepErrorMessageField)
	if !found {
		return "", false
	}
	var terminal bool
	var body []byte
	if !walkProto(errMsg, func(field, wire uint64, varint uint64, bytesVal []byte) {
		switch {
		case field == terminalErrorFlagField && wire == wireVarint && varint == 1:
			terminal = true
		case field == errorBodyField && wire == wireBytes:
			body = bytesVal
		}
	}) {
		return "", false
	}
	if !terminal || len(body) == 0 {
		return "", false
	}
	return decodeErrorBody(body)
}

// decodeErrorBody selects the most specific non-empty message from a native error details protobuf.
func decodeErrorBody(body []byte) (string, bool) {
	var shortErr, fullErr, userErr string
	if !walkProto(body, func(field, wire uint64, _ uint64, bytesVal []byte) {
		if wire != wireBytes {
			return
		}
		switch field {
		case errorShortField:
			shortErr = string(bytesVal)
		case errorFullField:
			fullErr = string(bytesVal)
		case errorUserField:
			userErr = string(bytesVal)
		}
	}) {
		return "", false
	}
	for _, candidate := range []string{fullErr, userErr, shortErr} {
		if strings.TrimSpace(candidate) != "" {
			return candidate, true
		}
	}
	return "", false
}

// findProtoBytes returns the last length-delimited field matching target within one protobuf message.
func findProtoBytes(data []byte, target uint64) ([]byte, bool) {
	var found bool
	var out []byte
	if !walkProto(data, func(field, wire uint64, _ uint64, bytesVal []byte) {
		if field == target && wire == wireBytes {
			out, found = bytesVal, true
		}
	}) {
		return nil, false
	}
	return out, found
}

// walkProto decodes wire fields from data and reports false if the buffer is truncated or uses an unknown wire type.
func walkProto(data []byte, visit func(field, wire, varint uint64, bytesVal []byte)) bool {
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		if n <= 0 {
			return false
		}
		data = data[n:]
		field, wire := tag>>wireTypeBits, tag&wireTypeMask
		switch wire {
		case wireVarint:
			value, vlen := binary.Uvarint(data)
			if vlen <= 0 {
				return false
			}
			data = data[vlen:]
			visit(field, wire, value, nil)
		case wireFixed64:
			const size = 8
			if len(data) < size {
				return false
			}
			data = data[size:]
		case wireBytes:
			length, llen := binary.Uvarint(data)
			if llen <= 0 || llen > len(data) {
				return false
			}
			rem := len(data) - llen
			//nolint:gosec // rem is non-negative because llen <= len(data) was just checked.
			if length > uint64(rem) {
				return false
			}
			data = data[llen:]
			visit(field, wire, 0, data[:length])
			data = data[length:]
		case wireFixed32:
			const size = 4
			if len(data) < size {
				return false
			}
			data = data[size:]
		default:
			return false
		}
	}
	return true
}
