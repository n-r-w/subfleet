package webmonitor

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/fileref"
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

// taskActivity adapts a durable activity row and extracts file links for complete managed chat messages.
func (s *Service) taskActivity(taskID string, row *ActivityRow) webcontroller.TaskActivity {
	var targets []fileref.Target
	// Only complete managed messages carry links. A fragment may not yet contain a full path.
	if c, ok := row.Chat.Get(); ok && row.ManagedCWD != "" && !c.Delta {
		switch {
		case row.Kind == execution.InputSent || row.Kind == execution.TurnSteered:
			targets = fileref.PlainTargets(c.Text)
		case row.Kind == execution.EventKind(execution.Text) || row.Kind == execution.TurnFinished:
			targets = fileref.MarkdownTargets(c.Text, false)
		}
	}
	return webcontroller.TaskActivity{
		FileLinks: s.fileLinks(targets, webcontroller.FileOrigin{
			Kind: webcontroller.FileOriginTask,
			ID:   taskID,
		}, row.ManagedCWD),
		Action:       row.Action,
		Seq:          row.Seq,
		Chat:         row.Chat,
		Cursor:       row.Cursor,
		CreatedAt:    row.CreatedAt,
		Kind:         row.Kind,
		SessionID:    row.SessionID,
		PromptNumber: row.PromptNumber,
		Outcome:      row.Outcome,
		StoppedBy:    row.StoppedBy,
		Workflow:     row.Workflow,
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
	argChanges         = "changes"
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
	case argChanges:
		var changes []map[string]any
		if !strings.HasPrefix(value, "[") || json.Unmarshal([]byte(value), &changes) != nil {
			return nil
		}
		paths := make([]string, 0, len(changes))
		for _, change := range changes {
			if path, ok := change[argPath].(string); ok {
				paths = append(paths, path)
			}
		}
		return paths
	}
	return nil
}
