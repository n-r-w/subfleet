package review

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"
)

// Default unavailability diagnostics, metadata note templates, and absent-mode sentinel shared across Git adapters.
const (
	absentMode           = "000000"
	diagBinary           = "Binary file cannot be displayed as text"
	diagOversized        = "File exceeds the 1 MiB diff preview limit"
	diagConflict         = "Unmerged conflict cannot be displayed inline"
	diagDirectory        = "Untracked directory. Review its contents in the nested repository."
	diagSubmodule        = "Git submodule change cannot be displayed as text"
	diagInaccessible     = "File contents cannot be read"
	renameNoteTemplate   = "Renamed from %s to %s"
	modeNoteTemplate     = "File mode changed (%s -> %s)"
	noteEOLChanged       = "Line endings changed"
	noteBOMChanged       = "UTF-8 BOM changed"
	noteBOMAndEOLChanged = "Line endings and UTF-8 BOM changed"
	metadataNoteSep      = "; "
	utf8BOM              = "\xef\xbb\xbf"
)

// TextComparisonInput holds bounded neutral facts for classifying one comparison pair.
type TextComparisonInput struct {
	// Layer names the comparison layer (staged, unstaged, committed, or commit).
	Layer string
	// OldName is the path of the before side, when present.
	OldName mo.Option[string]
	// NewName is the path of the after side, when present.
	NewName mo.Option[string]
	// OldMode is the Git octal mode of the before side, when known.
	OldMode string
	// NewMode is the Git octal mode of the after side, when known.
	NewMode string
	// OldContent holds the exact bounded before bytes, when present.
	OldContent mo.Option[[]byte]
	// NewContent holds the exact bounded after bytes, when present.
	NewContent mo.Option[[]byte]
}

// IsBinaryContent reports whether data contains an embedded NUL byte or invalid UTF-8 sequences.
func IsBinaryContent(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
}

// BuildMetadataNote summarizes rename and file-mode transitions accompanying a comparison section.
func BuildMetadataNote(oldName, newName mo.Option[string], oldMode, newMode string) mo.Option[string] {
	var parts []string
	if oldPath, hasOld := oldName.Get(); hasOld {
		if newPath, hasNew := newName.Get(); hasNew && oldPath != newPath {
			parts = append(parts, fmt.Sprintf(renameNoteTemplate, oldPath, newPath))
		}
	}
	if oldMode != "" && newMode != "" && oldMode != absentMode && newMode != absentMode && oldMode != newMode {
		parts = append(parts, fmt.Sprintf(modeNoteTemplate, oldMode, newMode))
	}
	if len(parts) == 0 {
		return mo.None[string]()
	}
	return mo.Some(strings.Join(parts, metadataNoteSep))
}

// UnavailableSection explains why a change has no file content preview.
func UnavailableSection(layer string, preview Preview, diagnostic string) ComparisonSection {
	if diagnostic == "" {
		diagnostic = defaultUnavailableDiagnostic(preview)
	}
	return ComparisonSection{
		Layer:        layer,
		Preview:      preview,
		Kind:         SectionUnavailable,
		OldName:      mo.None[string](),
		NewName:      mo.None[string](),
		OldContent:   mo.None[string](),
		NewContent:   mo.None[string](),
		MetadataNote: mo.None[string](),
		PlainPatch:   mo.None[string](),
		Diagnostic:   mo.EmptyableToOption(diagnostic),
	}
}

// MetadataSection builds a bounded read-only metadata fallback section whose adapter attaches PlainPatch.
func MetadataSection(
	layer string,
	oldName, newName, note mo.Option[string],
) ComparisonSection {
	return ComparisonSection{
		Layer:        layer,
		Preview:      Text,
		Kind:         SectionMetadata,
		OldName:      oldName,
		NewName:      newName,
		OldContent:   mo.None[string](),
		NewContent:   mo.None[string](),
		MetadataNote: note,
		PlainPatch:   mo.None[string](),
		Diagnostic:   mo.None[string](),
	}
}

// ClassifyTextComparison validates bounded text sides and returns the classified ComparisonSection directly.
// Adapters attach PlainPatch when the returned section has Kind SectionMetadata.
func ClassifyTextComparison(in TextComparisonInput) ComparisonSection {
	oldBytes, hasOld := in.OldContent.Get()
	if hasOld && IsBinaryContent(oldBytes) {
		return UnavailableSection(in.Layer, Binary, "")
	}
	newBytes, hasNew := in.NewContent.Get()
	if hasNew && IsBinaryContent(newBytes) {
		return UnavailableSection(in.Layer, Binary, "")
	}

	note := BuildMetadataNote(in.OldName, in.NewName, in.OldMode, in.NewMode)
	if hasOld && hasNew {
		if bytes.Equal(oldBytes, newBytes) {
			return MetadataSection(in.Layer, in.OldName, in.NewName, note)
		}
		if encodingNote, ok := encodingOnlyDifference(oldBytes, newBytes); ok {
			return MetadataSection(in.Layer, in.OldName, in.NewName, appendMetadataNote(note, encodingNote))
		}
	}

	return ComparisonSection{
		Layer:        in.Layer,
		Preview:      Text,
		Kind:         SectionText,
		OldName:      in.OldName,
		NewName:      in.NewName,
		OldContent:   mo.TupleToOption(string(oldBytes), hasOld),
		NewContent:   mo.TupleToOption(string(newBytes), hasNew),
		MetadataNote: note,
		PlainPatch:   mo.None[string](),
		Diagnostic:   mo.None[string](),
	}
}

// defaultUnavailableDiagnostic provides a concise factual reason when no low-level error message exists.
func defaultUnavailableDiagnostic(preview Preview) string {
	switch preview {
	case Binary:
		return diagBinary
	case Oversized:
		return diagOversized
	case Conflict:
		return diagConflict
	case Directory:
		return diagDirectory
	case Submodule:
		return diagSubmodule
	case Text, Inaccessible:
		return diagInaccessible
	default:
		return diagInaccessible
	}
}

// encodingOnlyDifference reports whether two byte-different texts match once one leading UTF-8 BOM
// is stripped and CRLF/CR line endings are normalized to LF, preserving trailing-newline differences.
func encodingOnlyDifference(oldBytes, newBytes []byte) (string, bool) {
	bom := []byte(utf8BOM)
	oldHasBOM := bytes.HasPrefix(oldBytes, bom)
	newHasBOM := bytes.HasPrefix(newBytes, bom)
	oldBody := bytes.TrimPrefix(oldBytes, bom)
	newBody := bytes.TrimPrefix(newBytes, bom)
	if !bytes.Equal(normalizeLineEndings(oldBody), normalizeLineEndings(newBody)) {
		return "", false
	}
	bomChanged := oldHasBOM != newHasBOM
	eolChanged := !bytes.Equal(oldBody, newBody)
	switch {
	case bomChanged && eolChanged:
		return noteBOMAndEOLChanged, true
	case bomChanged:
		return noteBOMChanged, true
	case eolChanged:
		return noteEOLChanged, true
	default:
		return "", false
	}
}

// normalizeLineEndings converts CRLF and lone CR separators to LF without altering trailing newline presence.
func normalizeLineEndings(data []byte) []byte {
	if bytes.IndexByte(data, '\r') < 0 {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		if data[i] == '\r' {
			out = append(out, '\n')
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			continue
		}
		out = append(out, data[i])
	}
	return out
}

// appendMetadataNote appends extra to an optional semicolon-delimited metadata note.
func appendMetadataNote(base mo.Option[string], extra string) mo.Option[string] {
	if existing, ok := base.Get(); ok && existing != "" {
		return mo.Some(existing + metadataNoteSep + extra)
	}
	return mo.Some(extra)
}
