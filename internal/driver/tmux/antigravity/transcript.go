package antigravity

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
)

const (
	brainDir  = "brain"         // brainDir holds the conversation directories.
	explicit  = "USER_EXPLICIT" // explicit identifies literal user input rather than internal prompts.
	userInput = "USER_INPUT"    // userInput is the input record discriminator.
	maxRecord = 16 << 20        // maxRecord bounds a single native transcript record.
)

// transcript keeps the byte cursor and file identity for one observed native journal.
type transcript struct {
	path   string
	file   os.FileInfo
	offset int64
	size   int64
}

// recordBody retains untyped diagnostic values without converting their contents.
type recordBody struct {
	Type     string         `json:"type"`
	Source   string         `json:"source"`
	Thinking string         `json:"thinking"`
	Content  jsontext.Value `json:"content"`
	Error    jsontext.Value `json:"error"`
	Status   string         `json:"status"`
	Calls    []struct {
		Name string         `json:"name"`
		Args jsontext.Value `json:"args"`
	} `json:"tool_calls"`
}

// diagnosticText preserves native strings or the original encoding of structured errors.
func diagnosticText(value jsontext.Value) string {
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

// newTranscript resolves the journal for a validated native conversation ID.
func newTranscript(dataDir, id string) (transcript, error) {
	if !nativeID.MatchString(id) {
		return transcript{}, fmt.Errorf("invalid Antigravity conversation ID %q", id)
	}
	const log = "transcript_full.jsonl"
	path := filepath.Join(dataDir, brainDir, id, ".system_generated", "logs", log)
	return transcript{
		path:   path,
		file:   nil,
		offset: 0,
		size:   0,
	}, nil
}

// baseline skips existing native records and refuses a missing or shortened accepted journal.
func (t *transcript) baseline(previous int64) (err error) {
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

// identity records the filesystem identity used to compare an open transcript across daemon processes.
func (t *transcript) identity() string {
	if t.file == nil {
		return ""
	}
	if stat, ok := t.file.Sys().(*syscall.Stat_t); ok {
		const format = "%d:%d"
		return fmt.Sprintf(format, stat.Dev, stat.Ino)
	}
	return ""
}

// shrank describes the first byte that current native evidence no longer contains.
func (t *transcript) shrank(previous int64) error {
	return fmt.Errorf("native Antigravity transcript shrank below byte %d: %s", previous, t.path)
}

// open verifies the native journal still represents the observed evidence.
func (t *transcript) open() (*os.File, error) {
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
func (t *transcript) verify(info os.FileInfo) error {
	if t.file != nil && !os.SameFile(t.file, info) {
		return fmt.Errorf("native Antigravity transcript was replaced: %s", t.path)
	}
	if info.Size() < t.size {
		return t.shrank(t.size)
	}
	return nil
}

// scan visits only complete records and leaves following records untouched when the visitor stops.
func (t *transcript) scan(visit func(recordBody, int64) bool) (err error) {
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
		var record recordBody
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

// splitRecord leaves a nonterminated tail in the file for the next poll.
func splitRecord(data []byte, _ bool) (advance int, record []byte, err error) {
	if end := bytes.IndexByte(data, '\n'); end >= 0 {
		return end + 1, data[:end], nil
	}
	return 0, nil, nil
}

// applyRecord normalizes only records after the acknowledged input and keeps the latest candidate answer.
func (c *checkpoint) applyRecord(r recordBody, at int64, progress *[]state.Progress) (bool, error) {
	const model, system, done, failed = "MODEL", "SYSTEM", "DONE", "ERROR"
	const planner, generic, systemError = "PLANNER_RESPONSE", "GENERIC", "ERROR_MESSAGE"
	switch {
	case r.Type == planner && r.Source == model:
		return c.applyPlanner(r, at, progress)
	case r.Type == generic && r.Source == model && len(c.Calls) != 0 && (r.Status == done || r.Status == failed):
		id := c.Calls[0]
		c.Calls = c.Calls[1:]
		*progress = append(*progress, state.Progress{
			Kind:    state.ToolResult,
			Text:    diagnosticText(r.Error),
			Tool:    "",
			ToolID:  id,
			Subject: "",
			Args:    nil,
			Failed:  r.Status == failed,
		})
	case r.Type == systemError && r.Source == system:
		c.TerminalBeforeInterrupt = false
		c.Error = diagnosticText(r.Error)
		if c.Error == "" {
			c.Error = diagnosticText(r.Content)
		}
		if c.Error == "" {
			const missingMessage = "Antigravity reported an error without a message"
			c.Error = missingMessage
		}
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Diagnostic,
				Text:    c.Error,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
		return true, nil
	}
	return false, nil
}

// applyPlanner decodes text strictly and treats a tool request as progress rather than an answer.
func (c *checkpoint) applyPlanner(r recordBody, at int64, progress *[]state.Progress) (bool, error) {
	var text string
	if len(r.Content) != 0 {
		if err := json.Unmarshal(r.Content, &text); err != nil {
			return false, fmt.Errorf("decode Antigravity planner content at byte %d: %w", at, err)
		}
	}
	c.TerminalBeforeInterrupt = false
	c.Answer, c.Error = "", ""
	if r.Thinking != "" {
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Thinking,
				Text:    r.Thinking,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
	}
	for i, call := range r.Calls {
		id := strconv.FormatInt(at, 10) + ":" + strconv.Itoa(i)
		c.Calls = append(c.Calls, id)
		args := common.ToolArguments(call.Args)
		subject := common.ToolSubject(args,
			"CommandLine", "command", "Path", "file_path", "path", "symbol_query", "query", "url", "ToolName",
		)
		*progress = append(*progress, state.Progress{
			Kind:    state.ToolCall,
			Text:    "",
			Tool:    call.Name,
			ToolID:  id,
			Subject: subject,
			Args:    args,
			Failed:  false,
		})
	}
	if text != "" {
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Text,
				Text:    text,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
		if len(r.Calls) == 0 && strings.TrimSpace(text) != "" {
			c.Answer = text
		}
	}
	return c.Answer != "", nil
}
