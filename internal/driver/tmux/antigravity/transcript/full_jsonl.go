// Package transcript reads and validates Antigravity full JSONL conversation transcripts.
package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

const (
	// BrainDir holds the conversation directories under Antigravity's data directory.
	BrainDir = "brain"
	// Explicit identifies literal user input rather than internal prompts.
	Explicit = "USER_EXPLICIT"
	// UserInput is the input record discriminator.
	UserInput = "USER_INPUT"

	maxRecord = 16 << 20 // maxRecord bounds a single native transcript record.
)

// nativeID limits conversation identities to native filename components.
var nativeID = regexp.MustCompile(`^[0-9a-f-]+$`)

// Transcript keeps the byte cursor and file identity for one observed native journal.
type Transcript struct {
	path   string
	file   os.FileInfo
	offset int64
	size   int64
}

// RecordBody retains untyped diagnostic values without converting their contents.
type RecordBody struct {
	StepIndex *int64         `json:"step_index"`
	Type      string         `json:"type"`
	Source    string         `json:"source"`
	Thinking  string         `json:"thinking"`
	Content   jsontext.Value `json:"content"`
	Error     jsontext.Value `json:"error"`
	Status    string         `json:"status"`
	Calls     []struct {
		Name string         `json:"name"`
		Args jsontext.Value `json:"args"`
	} `json:"tool_calls"`
}

// DiagnosticText preserves native strings or the original encoding of structured errors.
func DiagnosticText(value jsontext.Value) string {
	kind := value.Kind()
	if kind == jsontext.KindInvalid || kind == jsontext.KindNull {
		return ""
	}
	if kind == jsontext.KindString {
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			return text
		}
	}
	return string(value)
}

// Open resolves the journal for a validated native conversation ID.
func Open(dataDir, id string) (Transcript, error) {
	if !nativeID.MatchString(id) {
		return Transcript{}, fmt.Errorf("invalid Antigravity conversation ID %q", id)
	}
	const log = "transcript_full.jsonl"
	path := filepath.Join(dataDir, BrainDir, id, ".system_generated", "logs", log)
	return Transcript{
		path:   path,
		file:   nil,
		offset: 0,
		size:   0,
	}, nil
}

// Offset returns the current committed byte offset in the transcript.
func (t *Transcript) Offset() int64 { return t.offset }

// Size returns the latest verified byte size of the transcript.
func (t *Transcript) Size() int64 { return t.size }

// Baseline skips existing native records and refuses a missing or shortened accepted journal.
func (t *Transcript) Baseline(previous int64) (err error) {
	file, err := t.open()
	if errors.Is(err, os.ErrNotExist) && previous == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if t.size < previous {
		return t.shrank(previous)
	}
	if t.size > 0 {
		var end [1]byte
		if _, readErr := file.ReadAt(end[:], t.size-1); readErr != nil {
			return fmt.Errorf("read Antigravity transcript baseline: %w", readErr)
		}
		if end[0] != '\n' {
			return fmt.Errorf("unfinished record in Antigravity transcript baseline: %q", t.path)
		}
	}
	t.offset = t.size
	return nil
}

// Identity records the filesystem identity used to compare an open transcript across daemon processes.
func (t *Transcript) Identity() string {
	if t.file == nil {
		return ""
	}
	if stat, ok := t.file.Sys().(*syscall.Stat_t); ok {
		const format = "%d:%d"
		return fmt.Sprintf(format, stat.Dev, stat.Ino)
	}
	return ""
}

// Restore opens the original journal at the last committed, complete record boundary.
func (t *Transcript) Restore(offset, size int64, expectedIdentity string) (err error) {
	t.offset, t.size = offset, size
	file, err := t.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if t.Identity() != expectedIdentity {
		return fmt.Errorf("native Antigravity transcript was replaced: %s", t.path)
	}
	var end [1]byte
	if _, readErr := file.ReadAt(end[:], offset-1); readErr != nil {
		return fmt.Errorf("read Antigravity transcript checkpoint: %w", readErr)
	}
	if end[0] != '\n' {
		return fmt.Errorf("saved Antigravity checkpoint is not a record boundary: %s byte %d", t.path, offset)
	}
	return nil
}

// CheckSettledTail rejects new native input that the settled conversation did not authorize.
func (t *Transcript) CheckSettledTail(ctx context.Context, id string) error {
	var cause error
	err := t.Scan(func(record RecordBody, _ int64) bool {
		if cause = ctx.Err(); cause != nil {
			return false
		}
		if record.Type == UserInput && record.Source == Explicit {
			cause = fmt.Errorf("unexpected explicit input after settled Antigravity conversation %q", id)
			return false
		}
		return true
	})
	return errors.Join(err, cause)
}

// Scan visits only complete records and leaves following records untouched when the visitor stops.
func (t *Transcript) Scan(visit func(RecordBody, int64) bool) (err error) {
	file, err := t.open()
	if errors.Is(err, os.ErrNotExist) && t.file == nil {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	scanner := bufio.NewScanner(io.NewSectionReader(file, t.offset, t.size-t.offset))
	scanner.Buffer(nil, maxRecord)
	scanner.Split(splitRecord)
	for scanner.Scan() {
		at := t.offset
		data := scanner.Bytes()
		t.offset += int64(len(data)) + 1
		if len(bytes.TrimSpace(data)) == 0 {
			continue
		}
		var record RecordBody
		if decodeErr := json.Unmarshal(data, &record); decodeErr != nil {
			return fmt.Errorf("decode Antigravity transcript at byte %d: %w", at, decodeErr)
		}
		if record.Type == "" {
			return fmt.Errorf("missing type in Antigravity transcript record at byte %d", at)
		}
		if !visit(record, at) {
			break
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return fmt.Errorf("read Antigravity transcript at byte %d: %w", t.offset, scanErr)
	}
	current, err := os.Stat(t.path)
	if err != nil {
		return fmt.Errorf("verify Antigravity transcript after read: %w", err)
	}
	if verifyErr := t.verify(current); verifyErr != nil {
		return verifyErr
	}
	t.size = current.Size()
	return nil
}

// shrank describes the first byte that current native evidence no longer contains.
func (t *Transcript) shrank(previous int64) error {
	return fmt.Errorf("native Antigravity transcript shrank below byte %d: %s", previous, t.path)
}

// open verifies the native journal still represents the observed evidence.
func (t *Transcript) open() (*os.File, error) {
	file, err := os.Open(t.path)
	if err != nil {
		return nil, fmt.Errorf("open Antigravity transcript: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if verifyErr := t.verify(info); verifyErr != nil {
		return nil, errors.Join(verifyErr, file.Close())
	}
	t.file, t.size = info, info.Size()
	return file, nil
}

// verify treats replaced files and shrinking byte evidence as observation loss.
func (t *Transcript) verify(info os.FileInfo) error {
	if t.file != nil && !os.SameFile(t.file, info) {
		return fmt.Errorf("native Antigravity transcript was replaced: %s", t.path)
	}
	if info.Size() < t.size {
		return t.shrank(t.size)
	}
	return nil
}

// splitRecord leaves a nonterminated tail in the file for the next poll.
func splitRecord(data []byte, _ bool) (advance int, record []byte, err error) {
	if end := bytes.IndexByte(data, '\n'); end >= 0 {
		return end + 1, data[:end], nil
	}
	return 0, nil, nil
}
