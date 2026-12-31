package webmonitor

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/fileref"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// fileLinks resolves candidate file targets and issues origin-scoped grants for allowed paths.
func (s *Service) fileLinks(
	targets []fileref.Target,
	origin webcontroller.FileOrigin,
	cwd string,
) []webcontroller.TranscriptFileLink {
	var links []webcontroller.TranscriptFileLink
	for raw, ref := range fileref.Resolve(targets, cwd, s.homeDir) {
		token := s.grants.IssueGrant(origin, ref.Path)
		if token != "" {
			links = append(links, webcontroller.TranscriptFileLink{
				RawTarget: raw,
				Token:     token,
				LineStart: ref.Start,
				LineEnd:   ref.End,
			})
		}
	}
	return links
}

// prepareTaskActivityDisplay issues grants from raw arguments before formatting the projected row for delivery.
func (s *Service) prepareTaskActivityDisplay(taskID, cwd string, row *webcontroller.TaskActivity) {
	s.addTaskFileLinks(taskID, cwd, row)
	if c, ok := row.Chat.Get(); ok {
		c.ToolArgs = formatManagedToolArgs(c.ToolArgs)
		row.Chat = mo.Some(c)
	}
}

// formatManagedToolArgs preserves original keys and strings, and renders other values as canonical display text.
func formatManagedToolArgs(args map[string]any) map[string]any {
	if len(args) == 0 {
		return args // Preserve the wire distinction between absent and explicitly empty arguments.
	}
	formatted := make(map[string]any, len(args))
	for key, value := range args {
		if text, ok := value.(string); ok {
			formatted[key] = text
		} else {
			formatted[key] = transcript.FormatToolArgument(value)
		}
	}
	return formatted
}

// addTaskFileLinks issues grants for a visible emitted managed row after projection and selection.
func (s *Service) addTaskFileLinks(taskID, cwd string, row *webcontroller.TaskActivity) {
	c, ok := row.Chat.Get()
	if !ok || row.Hidden || cwd == "" || c.Delta {
		return
	}
	origin := webcontroller.FileOrigin{
		Kind: webcontroller.FileOriginTask,
		ID:   taskID,
	}
	switch {
	case row.Outgoing.IsSome() || row.Kind == execution.InputSent || row.Kind == execution.TurnSteered:
		row.FileLinks = s.fileLinks(fileref.PlainTargets(c.Text), origin, cwd)
	case row.Kind == execution.EventKind(execution.Text) || row.Kind == execution.TurnFinished:
		row.FileLinks = s.fileLinks(fileref.MarkdownTargets(c.Text), origin, cwd)
	case row.Kind == execution.EventKind(execution.ToolCall) || row.Kind == execution.EventKind(execution.ToolResult):
		// Use sanitized display arguments, never the tool output or diagnostics.
		for key, value := range c.ToolArgs {
			if links := s.fileLinks(
				toolTargets(key, transcript.FormatToolArgument(value)),
				origin,
				cwd,
			); len(
				links,
			) > 0 {
				if row.ToolArgLinks == nil {
					row.ToolArgLinks = make(map[string][]webcontroller.TranscriptFileLink)
				}
				row.ToolArgLinks[key] = links
			}
		}
	}
}

// taskActivity adapts durable activity without issuing file grants.
func taskActivity(row *ActivityRow) webcontroller.TaskActivity {
	child, hasChild := row.ChildSettlement.Get()
	return webcontroller.TaskActivity{
		AttentionEligible:   false,
		Outgoing:            projectOutgoing(row),
		OutgoingChange:      projectOutgoingChange(row),
		FileLinks:           nil,
		ToolArgLinks:        nil,
		ChildSettlement:     mo.TupleToOption(webcontroller.ChildSettlement(child), hasChild),
		Action:              row.Action,
		Seq:                 row.Seq,
		Chat:                row.Chat,
		Cursor:              row.Cursor,
		EndCursor:           mo.None[int64](),
		ToolPreview:         "",
		ToolPayloadDeferred: deferNestedPayload(row.Chat.OrEmpty().NestedTools),
		ToolAnchorCursor:    mo.None[int64](),
		CreatedAt:           row.CreatedAt,
		CompletedAt:         row.CompletedAt,
		Kind:                row.Kind,
		SessionID:           row.SessionID,
		PromptNumber:        row.PromptNumber,
		Outcome:             row.Outcome,
		StoppedBy:           row.StoppedBy,
		Workflow:            row.Workflow,
		WorkflowCall:        mo.None[webcontroller.WorkflowCall](),
		Subagent:            mo.None[webcontroller.TranscriptSubagentCall](),
		Hidden:              false,
		Update:              false,
	}
}

// toolTargets extracts bounded, non-glob file targets from a normalized tool argument key/value pair.
func toolTargets(key, value string) []fileref.Target {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	candidates := argumentValues(key, value)
	var targets []fileref.Target
	for _, candidate := range candidates {
		if candidate != "" && candidate != `""` && len(candidate) <= fileref.MaxPathBytes &&
			!strings.ContainsAny(candidate, "\r\n*") {
			targets = append(targets, fileref.Target{
				Raw:      candidate,
				Markdown: false,
			})
		}
	}
	return targets
}

// Normalized tool protocol keys. This is a closed list, not a suffix match.
const (
	argPath            = "path"
	argFilePath        = "filepath"
	argFile            = "file"
	argTargetFile      = "targetfile"
	argTargetPath      = "targetpath"
	argAbsolutePath    = "absolutepath"
	argSourcePath      = "sourcepath"
	argSrcPath         = "srcpath"
	argDestinationPath = "destinationpath"
	argDestPath        = "destpath"
	argDstPath         = "dstpath"
	argNotebookPath    = "notebookpath"
	argDocumentPath    = "documentpath"
	argFilename        = "filename"
	argInputFile       = "inputfile"
	argOutputFile      = "outputfile"
	argPaths           = "paths"
	argFilePaths       = "filepaths"
	argFiles           = "files"
	argTargetFiles     = "targetfiles"
)

// argumentValues parses raw tool argument strings into candidate file paths for allowlisted keys or file URIs.
func argumentValues(key, raw string) []string {
	value := strings.TrimSpace(raw)
	multiline := strings.ContainsAny(raw, "\r\n")
	if multiline && !strings.HasPrefix(value, "[") {
		return nil
	}
	if fileref.IsFileURI(value) {
		return []string{value}
	}
	// Only positive path keys qualify: directories, commands, queries and prose
	// cannot grant access except through the explicit URI case above.
	switch key {
	case argPath, argFilePath, argFile, argTargetFile, argTargetPath, argAbsolutePath, argSourcePath,
		argSrcPath, argDestinationPath, argDestPath, argDstPath, argNotebookPath, argDocumentPath,
		argFilename, argInputFile, argOutputFile, argPaths, argFilePaths, argFiles, argTargetFiles:
		if !strings.HasPrefix(value, "[") {
			return []string{value}
		}
		data := jsontext.Value(value)
		var paths []string
		if json.Unmarshal(data, &paths) == nil {
			return paths
		}
		// Bracket-leading route paths such as [id]/page.tsx are ordinary scalars.
		if !multiline && !data.IsValid() {
			return []string{value}
		}
	}
	return nil
}
