package status

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Protobuf wire constants, step field numbers, and verification error markers.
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

	stepErrorMessageField  = 24 // stepErrorMessageField holds the nested CortexStepErrorMessage payload inside a step.
	errorBodyField         = 3  // errorBodyField holds the nested CortexErrorDetails message inside ErrorMessage.
	terminalErrorFlagField = 5  // terminalErrorFlagField is should_show_user marking a terminal turn-ending error step.

	errorUserMessageField     = 1  // errorUserMessageField is CortexErrorDetails.user_error_message.
	errorShortField           = 2  // errorShortField is CortexErrorDetails.short_error.
	errorFullField            = 3  // errorFullField is CortexErrorDetails.full_error.
	errorDetailsField         = 5  // errorDetailsField is CortexErrorDetails.details.
	errorStructuredPartsField = 8  // errorStructuredPartsField is CortexErrorDetails.structured_error_parts.
	errorModelMessageField    = 9  // errorModelMessageField is CortexErrorDetails.model_error_message.
	errorRPCDetailsField      = 10 // errorRPCDetailsField is CortexErrorDetails.rpc_error_details.

	structuredPartTextField = 1 // structuredPartTextField is StructuredErrorPart.text.
	structuredPartURLField  = 4 // structuredPartURLField is StructuredErrorPart.url.

	validationRequiredToken = "VALIDATION_REQUIRED" // validationRequiredToken identifies account verification errors.
	validationURLKey        = "validation_url"      // validationURLKey identifies the JSON verification URL field.
)

// Regular expressions extracting verification URLs from JSON and free-form error text.
var (
	// jsonValidationURLPattern matches validation_url values in JSON payloads.
	jsonValidationURLPattern = regexp.MustCompile(`"validation_url"\s*:\s*"((?:[^"\\]|\\.)+)"`)
	// escapedValidationURLPattern matches validation_url values inside backslash-escaped JSON strings.
	escapedValidationURLPattern = regexp.MustCompile(`\\"validation_url\\"\s*:\s*\\"((?:[^"\\]|\\[^"])+)\\"`)
	// httpURLPattern matches HTTP(S) URLs embedded in verification error messages.
	httpURLPattern = regexp.MustCompile(`https?://[^\s"'<>\\]+`)
)

// TerminalError holds a decoded native conversation error step and its supplementary diagnostic fields.
type TerminalError struct {
	StepIndex       int64  // StepIndex is the native SQLite step index of the error row.
	Message         string // Message is the combined primary error text and structured parts.
	ValidationURL   string // ValidationURL holds an extracted account verification URL, if any.
	Details         string // Details holds the raw CortexErrorDetails.details field.
	RPCErrorDetails string // RPCErrorDetails holds the raw CortexErrorDetails.rpc_error_details field.
}

// ReadTerminalError inspects the latest conversation step when a terminal error was omitted from the JSONL journal.
func ReadTerminalError(ctx context.Context, dataDir, id string, afterStep int64) (TerminalError, bool, error) {
	return readConversationError(dataDir, id, func(db *sql.DB) (TerminalError, bool, error) {
		return queryTerminalError(ctx, db, id, afterStep)
	})
}

// ReadErrorStep inspects the newest error step at or after fromStep to enrich an already-observed JSONL error.
func ReadErrorStep(ctx context.Context, dataDir, id string, fromStep int64) (TerminalError, bool, error) {
	return readConversationError(dataDir, id, func(db *sql.DB) (TerminalError, bool, error) {
		return queryErrorStep(ctx, db, id, fromStep)
	})
}

// readConversationError opens a conversation SQLite database read-only without creating WAL files and runs query.
func readConversationError(
	dataDir, id string,
	query func(*sql.DB) (TerminalError, bool, error),
) (TerminalError, bool, error) {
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
	result, found, err := runConversationQuery(path, id, wal, query)
	if wal || err != nil {
		return result, found, err
	}
	// If the writer opened a WAL while reading, the immutable sample may be stale.
	if nowLive, checkErr := walPresent(path); nowLive || checkErr != nil {
		if checkErr != nil {
			return TerminalError{}, false, checkErr
		}
		return runConversationQuery(path, id, true, query)
	}
	return result, found, nil
}

// runConversationQuery opens one read-only SQLite handle, runs query, and closes the handle.
func runConversationQuery(
	path, id string,
	live bool,
	query func(*sql.DB) (TerminalError, bool, error),
) (_ TerminalError, _ bool, err error) {
	db, err := openReadOnly(path, live)
	if err != nil {
		return TerminalError{}, false, fmt.Errorf("open Antigravity conversation %q database: %w", id, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return query(db)
}

// queryTerminalError reads the latest step row from one native conversation database.
func queryTerminalError(ctx context.Context, db *sql.DB, id string, afterStep int64) (TerminalError, bool, error) {
	const selectLatest = `SELECT idx, step_type, status,
 CASE WHEN idx > ? AND step_type = ? AND status = ? THEN step_payload ELSE NULL END
 FROM steps ORDER BY idx DESC LIMIT 1`
	var idx int64
	var stepType, stepStatus int
	var payload []byte
	err := db.QueryRowContext(ctx, selectLatest, afterStep, errorStepType, doneStepStatus).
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
	decoded, ok := decodeErrorStep(payload, true)
	if !ok {
		return TerminalError{}, false, nil
	}
	decoded.StepIndex = idx
	return decoded, true, nil
}

// queryErrorStep reads the newest completed error step at or after fromStep regardless of later non-error steps.
func queryErrorStep(ctx context.Context, db *sql.DB, id string, fromStep int64) (TerminalError, bool, error) {
	const selectError = `SELECT idx, step_payload
 FROM steps WHERE idx >= ? AND step_type = ? AND status = ?
 ORDER BY idx DESC LIMIT 1`
	var idx int64
	var payload []byte
	err := db.QueryRowContext(ctx, selectError, fromStep, errorStepType, doneStepStatus).Scan(&idx, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return TerminalError{}, false, nil
	}
	if err != nil {
		return TerminalError{}, false, fmt.Errorf("read Antigravity conversation %q error step: %w", id, err)
	}
	decoded, ok := decodeErrorStep(payload, false)
	if !ok {
		return TerminalError{}, false, nil
	}
	decoded.StepIndex = idx
	return decoded, true, nil
}

// decodeErrorStep extracts CortexErrorDetails from a native ERROR_MESSAGE protobuf payload.
func decodeErrorStep(payload []byte, requireTerminal bool) (TerminalError, bool) {
	errMsg, found := findProtoBytes(payload, stepErrorMessageField)
	if !found {
		return TerminalError{}, false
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
		return TerminalError{}, false
	}
	if (requireTerminal && !terminal) || len(body) == 0 {
		return TerminalError{}, false
	}
	return decodeErrorBody(body)
}

// rawErrorDetails holds decoded wire fields from one CortexErrorDetails message.
type rawErrorDetails struct {
	userErr    string   // userErr is CortexErrorDetails.user_error_message.
	shortErr   string   // shortErr is CortexErrorDetails.short_error.
	fullErr    string   // fullErr is CortexErrorDetails.full_error.
	details    string   // details is CortexErrorDetails.details.
	modelErr   string   // modelErr is CortexErrorDetails.model_error_message.
	rpcDetails string   // rpcDetails is CortexErrorDetails.rpc_error_details.
	partTexts  []string // partTexts accumulates non-empty StructuredErrorPart.text entries.
	partURL    string   // partURL holds the first non-empty StructuredErrorPart.url entry.
}

// parseErrorBody walks the protobuf wire fields of CortexErrorDetails.
func parseErrorBody(body []byte) (rawErrorDetails, bool) {
	var raw rawErrorDetails
	ok := walkProto(body, func(field, wire uint64, _ uint64, bytesVal []byte) {
		if wire != wireBytes {
			return
		}
		switch field {
		case errorUserMessageField:
			raw.userErr = string(bytesVal)
		case errorShortField:
			raw.shortErr = string(bytesVal)
		case errorFullField:
			raw.fullErr = string(bytesVal)
		case errorDetailsField:
			raw.details = string(bytesVal)
		case errorStructuredPartsField:
			raw.appendStructuredPart(bytesVal)
		case errorModelMessageField:
			raw.modelErr = string(bytesVal)
		case errorRPCDetailsField:
			raw.rpcDetails = string(bytesVal)
		}
	})
	return raw, ok
}

// appendStructuredPart extracts non-empty text and verification URL from one StructuredErrorPart.
func (r *rawErrorDetails) appendStructuredPart(data []byte) {
	text, url := decodeStructuredPart(data)
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		r.partTexts = append(r.partTexts, trimmed)
	}
	if r.partURL == "" {
		if trimmed := strings.TrimSpace(url); trimmed != "" {
			r.partURL = trimmed
		}
	}
}

// decodeErrorBody selects the most informative error text and verification URL from CortexErrorDetails.
func decodeErrorBody(body []byte) (TerminalError, bool) {
	raw, ok := parseErrorBody(body)
	if !ok {
		return TerminalError{}, false
	}
	primary := firstNonEmpty(raw.fullErr, raw.shortErr, raw.modelErr, raw.userErr)
	message := combineErrorText(primary, raw.partTexts)
	if message == "" {
		message = firstNonEmpty(raw.details, raw.rpcDetails)
	}
	validationURL := raw.partURL
	if validationURL == "" {
		validationURL = ExtractValidationURL(
			raw.details, raw.rpcDetails, raw.fullErr, raw.shortErr, raw.modelErr, raw.userErr, message,
		)
	}
	if strings.TrimSpace(message) == "" && validationURL == "" {
		return TerminalError{}, false
	}
	return TerminalError{
		StepIndex:       0,
		Message:         message,
		ValidationURL:   validationURL,
		Details:         raw.details,
		RPCErrorDetails: raw.rpcDetails,
	}, true
}

// decodeStructuredPart reads text and url fields from one nested StructuredErrorPart message.
func decodeStructuredPart(data []byte) (text, url string) {
	_ = walkProto(data, func(field, wire uint64, _ uint64, bytesVal []byte) {
		if wire != wireBytes {
			return
		}
		switch field {
		case structuredPartTextField:
			text = string(bytesVal)
		case structuredPartURLField:
			url = string(bytesVal)
		}
	})
	return text, url
}

// firstNonEmpty returns the first candidate with non-whitespace content.
func firstNonEmpty(candidates ...string) string {
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) != "" {
			return candidate
		}
	}
	return ""
}

// combineErrorText appends non-redundant structured error part text to the primary message.
func combineErrorText(primary string, parts []string) string {
	result := primary
	for _, part := range parts {
		if part == "" || strings.Contains(result, part) {
			continue
		}
		if result == "" {
			result = part
		} else {
			result += "\n" + part
		}
	}
	return result
}

// ExtractValidationURL extracts a verification URL from JSON validation_url fields or VALIDATION_REQUIRED text.
func ExtractValidationURL(texts ...string) string {
	const captureGroups = 2
	for _, text := range texts {
		if text == "" {
			continue
		}
		if match := jsonValidationURLPattern.FindStringSubmatch(text); len(match) == captureGroups {
			if url := unescapeJSONString(match[1]); url != "" {
				return url
			}
		}
		if match := escapedValidationURLPattern.FindStringSubmatch(text); len(match) == captureGroups {
			if url := unescapeJSONString(match[1]); url != "" {
				return url
			}
		}
	}
	for _, text := range texts {
		if text == "" {
			continue
		}
		if !strings.Contains(text, validationRequiredToken) && !strings.Contains(text, validationURLKey) {
			continue
		}
		if raw := httpURLPattern.FindString(text); raw != "" {
			return strings.TrimRight(raw, ".,;:)]}")
		}
	}
	return ""
}

// unescapeJSONString decodes JSON string escapes such as \u0026 and \/ into a plain URL string.
func unescapeJSONString(raw string) string {
	normalized := strings.ReplaceAll(raw, `\\u`, `\u`)
	var decoded string
	if err := json.Unmarshal([]byte(`"`+normalized+`"`), &decoded); err == nil && strings.TrimSpace(decoded) != "" {
		return strings.TrimSpace(decoded)
	}
	return strings.TrimSpace(raw)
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
