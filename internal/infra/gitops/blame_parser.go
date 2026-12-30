package gitops

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Porcelain framing and memory budgets apply to metadata, not verified source rows.
const (
	blameHeaderLimit   = 64 << 10
	blameMetadataLimit = 16 << 20
	blameShortOID      = 7
	blameSourceMarker  = '\t'
	blameAuthorKey     = "author"
	blameTimeKey       = "author-time"
	blameSubjectKey    = "summary"
	blameFilenameKey   = "filename"
)

// errBlameShortOutput allows a natural failing Git exit to explain incomplete stdout.
var errBlameShortOutput = errors.New("blame output ended before all source rows were verified")

// blameOrigin tracks the first path Git reported for a commit and its position in deduplicated metadata.
type blameOrigin struct {
	index int    // Index in the commit table.
	path  string // First decoded filename, regardless of whether policy admits it.
}

// blameRow contains the header and optional metadata associated with one echoed source row.
type blameRow struct {
	oid        mo.Option[string] // Full commit OID, absent for uncommitted content.
	author     mo.Option[string] // Author when emitted by Git.
	authoredAt time.Time         // Author timestamp when emitted by Git.
	subject    mo.Option[string] // Summary when emitted by Git.
	filename   string            // Decoded filename when emitted by Git.
}

// applyMetadata extracts the fields needed for commit details, ignoring unrelated Git metadata.
func (r *blameRow) applyMetadata(header string) error {
	key, value, _ := strings.Cut(header, " ")
	switch key {
	case blameAuthorKey:
		r.author = mo.Some(value)
	case blameTimeKey:
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid Git blame author timestamp: %w", err)
		}
		r.authoredAt = time.Unix(seconds, 0).UTC()
	case blameSubjectKey:
		r.subject = mo.Some(value)
	case blameFilenameKey:
		path, err := blameFilename(value)
		if err != nil {
			return err
		}
		r.filename = path
	}
	return nil
}

// blameFilename decodes Git's C-quoted filenames while preserving unquoted UTF-8 bytes.
func blameFilename(value string) (string, error) {
	if strings.HasPrefix(value, `"`) {
		path, err := strconv.Unquote(value)
		if err != nil {
			return "", fmt.Errorf("invalid Git blame filename: %w", err)
		}
		return path, nil
	}
	return value, nil
}

// blameDecoder verifies source echoes and accumulates compact attributions in input order.
type blameDecoder struct {
	reader            *bufio.Reader // Porcelain stream with a bounded header buffer.
	path              string        // Current repository-relative path.
	allowPreviousPath func(string) bool
	metadataBytes     int                    // Cumulative metadata consumed in the stream.
	origins           map[string]blameOrigin // First historical origin for each seen commit.
	result            webfile.BlameResult    // Complete result being constructed, published only at EOF.
}

// parseBlamePorcelain decodes attribution while verifying each echoed row.
func parseBlamePorcelain(
	stream io.Reader, path string, content []byte, allowPreviousPath func(string) bool,
) (webfile.BlameResult, error) {
	d := blameDecoder{
		reader:            bufio.NewReaderSize(stream, blameHeaderLimit+1),
		path:              path,
		allowPreviousPath: allowPreviousPath,
		metadataBytes:     0,
		origins:           make(map[string]blameOrigin),
		result:            webfile.BlameResult{},
	}
	for {
		header, err := d.header()
		if errors.Is(err, io.EOF) {
			if len(content) != 0 {
				return webfile.BlameResult{}, errors.Join(webfile.ErrBlameIncompatibleContent, errBlameShortOutput)
			}
			return d.result, nil
		}
		if err != nil {
			return webfile.BlameResult{}, err
		}
		line := d.result.LineCount + 1
		if len(content) == 0 {
			return webfile.BlameResult{}, fmt.Errorf("%w: unexpected row %d", webfile.ErrBlameIncompatibleContent, line)
		}
		expected, remaining, newline := bytes.Cut(content, []byte{'\n'})
		if newline {
			expected = bytes.TrimSuffix(expected, []byte{'\r'})
		}
		if rowErr := d.readRow(header, line, expected); rowErr != nil {
			if errors.Is(rowErr, io.EOF) {
				rowErr = errors.Join(webfile.ErrBlameIncompatibleContent, errBlameShortOutput)
			}
			return webfile.BlameResult{}, fmt.Errorf("blame row %d: %w", line, rowErr)
		}
		content = remaining
	}
}

// header reads one complete bounded porcelain header, excluding its LF delimiter.
func (d *blameDecoder) header() (string, error) {
	raw, err := d.reader.ReadSlice('\n')
	if len(raw) > blameHeaderLimit+1 || errors.Is(err, bufio.ErrBufferFull) {
		return "", fmt.Errorf("blame header exceeds %d bytes", blameHeaderLimit)
	}
	if err != nil {
		if errors.Is(err, io.EOF) && len(raw) != 0 {
			return "", io.ErrUnexpectedEOF
		}
		return "", err
	}
	return string(raw[:len(raw)-1]), nil
}

// blameOID validates the row header and identifies an uncommitted line by its all-zero OID.
func blameOID(header string, line int) (mo.Option[string], error) {
	const lineFields, groupFields = 3, 4
	parts := strings.Fields(header)
	if (len(parts) != lineFields && len(parts) != groupFields) || !fullOID(parts[0]) {
		return mo.None[string](), errors.New("invalid Git blame row header")
	}
	original, originalErr := strconv.Atoi(parts[1])
	final, finalErr := strconv.Atoi(parts[2])
	if originalErr != nil || finalErr != nil || original < 1 || final != line {
		return mo.None[string](), errors.New("invalid Git blame row position")
	}
	if len(parts) == groupFields {
		if count, err := strconv.Atoi(parts[3]); err != nil || count < 1 {
			return mo.None[string](), errors.New("invalid Git blame group length")
		}
	}
	oid := parts[0]
	return mo.TupleToOption(oid, strings.Trim(oid, "0") != ""), nil
}

// readRow reads optional commit metadata, verifies the source echo, and adds one line of attribution.
func (d *blameDecoder) readRow(header string, line int, expected []byte) error {
	oid, err := blameOID(header, line)
	if err != nil {
		return err
	}
	row := blameRow{
		oid:        oid,
		author:     mo.None[string](),
		authoredAt: time.Time{},
		subject:    mo.None[string](),
		filename:   "",
	}
	if metadataErr := d.readMetadata(&row); metadataErr != nil {
		return metadataErr
	}
	if echoErr := d.verifyEcho(expected); echoErr != nil {
		return echoErr
	}
	if commitErr := d.recordCommit(row); commitErr != nil {
		return commitErr
	}
	d.recordBlock(line, oid)
	d.result.LineCount = line
	return nil
}

// readMetadata consumes commit metadata up to the next source marker without buffering the source row.
func (d *blameDecoder) readMetadata(row *blameRow) error {
	for {
		first, err := d.reader.Peek(1)
		if err != nil {
			return err
		}
		if first[0] == blameSourceMarker {
			_, discardErr := d.reader.Discard(1)
			return discardErr
		}
		header, err := d.header()
		if err != nil {
			return err
		}
		d.metadataBytes += len(header) + 1
		if d.metadataBytes > blameMetadataLimit {
			return fmt.Errorf("blame metadata exceeds %d bytes", blameMetadataLimit)
		}
		if metadataErr := row.applyMetadata(header); metadataErr != nil {
			return metadataErr
		}
	}
}

// verifyEcho compares bounded chunks directly with the source slice, then consumes the line separator.
func (d *blameDecoder) verifyEcho(expected []byte) error {
	for len(expected) != 0 {
		n := min(len(expected), d.reader.Size())
		echo, err := d.reader.Peek(n)
		if !bytes.Equal(echo, expected[:len(echo)]) {
			return webfile.ErrBlameIncompatibleContent
		}
		if err != nil {
			return err
		}
		if _, discardErr := d.reader.Discard(n); discardErr != nil {
			return discardErr
		}
		expected = expected[n:]
	}
	separator, err := d.reader.ReadByte()
	if err == nil && separator == '\r' {
		separator, err = d.reader.ReadByte()
	}
	if err != nil {
		return err
	}
	if separator != '\n' {
		return webfile.ErrBlameIncompatibleContent
	}
	return nil
}

// recordCommit remembers one commit and suppresses historical paths on conflicting filenames.
func (d *blameDecoder) recordCommit(row blameRow) error {
	oid, committed := row.oid.Get()
	if !committed {
		return nil
	}
	if origin, seen := d.origins[oid]; seen {
		// Porcelain re-emits filenames when attribution for one commit spans several paths.
		if row.filename != "" && row.filename != origin.path {
			d.result.Commits[origin.index].PreviousPath = mo.None[string]()
		}
		return nil
	}
	if row.filename == "" || row.author.IsNone() || row.subject.IsNone() || row.authoredAt.IsZero() {
		return errors.New("missing Git blame commit metadata")
	}
	previous := mo.None[string]()
	if row.filename != d.path && d.allowPreviousPath != nil && d.allowPreviousPath(row.filename) {
		previous = mo.Some(row.filename)
	}
	d.origins[oid] = blameOrigin{
		index: len(d.result.Commits),
		path:  row.filename,
	}
	d.result.Commits = append(d.result.Commits, webfile.BlameCommit{
		OID:          oid,
		ShortOID:     oid[:min(blameShortOID, len(oid))],
		Author:       row.author.OrEmpty(),
		AuthoredAt:   row.authoredAt,
		Subject:      row.subject.OrEmpty(),
		PreviousPath: previous,
	})
	return nil
}

// recordBlock joins consecutive rows attributed to the same commit or to local edits.
func (d *blameDecoder) recordBlock(line int, oid mo.Option[string]) {
	if last := len(d.result.Blocks) - 1; last >= 0 && d.result.Blocks[last].CommitOID == oid {
		d.result.Blocks[last].EndLine = line
		return
	}
	d.result.Blocks = append(d.result.Blocks, webfile.BlameBlock{
		StartLine: line,
		EndLine:   line,
		CommitOID: oid,
	})
}
