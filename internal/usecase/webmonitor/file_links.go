package webmonitor

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"html"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/samber/mo"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
)

const (
	fileScheme       = "file://"
	localFileHost    = "localhost"
	maxToolPathBytes = 4096
)

var (
	promptURI    = regexp.MustCompile(`(?:^|[^A-Za-z0-9+.-])((?i:file://).+)`)
	otherScheme  = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+.\-]*://|mailto:|javascript:|data:|tel:|about:)`)
	fragmentLine = regexp.MustCompile(`(?i)^L(\d+)(?:C\d+)?(?:-L?(\d+)(?:C\d+)?)?$`)
	suffixLine   = regexp.MustCompile(`:(\d+)(?::\d+|-(\d+))?$`)
)

type fileRef struct {
	path  string
	start mo.Option[int]
	end   mo.Option[int]
}

func fileLinks(
	targets []string,
	sessionID, cwd string,
	grants FileGrantIssuer,
	parse func(string, string) fileRef,
) []webcontroller.TranscriptFileLink {
	if len(targets) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(targets))
	var links []webcontroller.TranscriptFileLink
	for _, target := range targets {
		if seen[target] {
			continue
		}
		seen[target] = true
		ref := parse(target, cwd)
		if ref.path == "" {
			continue
		}
		token := grants.IssueGrant(sessionID, ref.path)
		if token != "" {
			links = append(links, webcontroller.TranscriptFileLink{
				RawTarget: target,
				Token:     token,
				LineStart: ref.start,
				LineEnd:   ref.end,
			})
		}
	}
	return links
}

func fileURI(raw string) bool {
	return len(raw) >= len(fileScheme) && strings.EqualFold(raw[:len(fileScheme)], fileScheme)
}

func parseMarkdownFileRef(raw, cwd string) fileRef {
	if fileURI(raw) {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, localFileHost) ||
			!filepath.IsAbs(u.Path) {
			return fileRef{}
		}
		return resolveRef(u.Path, u.Fragment, cwd, false)
	}
	path, fragment, _ := strings.Cut(raw, "#")
	return resolveRef(path, fragment, cwd, true)
}

func parseToolArgFileRef(raw, cwd string) fileRef {
	if fileURI(raw) {
		return parseMarkdownFileRef(raw, cwd)
	}
	path, fragment, ok := strings.Cut(raw, "#")
	if ok && !fragmentLine.MatchString(fragment) {
		path, fragment = raw, ""
	}
	return resolveRef(path, fragment, cwd, false)
}

func resolveRef(path, fragment, cwd string, decode bool) fileRef {
	if strings.HasPrefix(path, "//") || otherScheme.MatchString(path) {
		return fileRef{}
	}
	match := fragmentLine.FindStringSubmatch(fragment)
	if match == nil {
		match = suffixLine.FindStringSubmatch(path)
		if match != nil {
			path = strings.TrimSuffix(path, match[0])
		}
	}
	if decode {
		if decoded, err := url.PathUnescape(path); err == nil {
			path = decoded
		}
	}
	if path == "" || strings.ContainsRune(path, 0) {
		return fileRef{}
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsAbs(cwd) {
			return fileRef{}
		}
		path = filepath.Join(cwd, path)
	}
	ref := fileRef{
		path:  filepath.Clean(path),
		start: mo.None[int](),
		end:   mo.None[int](),
	}
	if match != nil {
		start, err := strconv.Atoi(match[1])
		if err == nil && start > 0 {
			ref.start = mo.Some(start)
			end, endErr := strconv.Atoi(match[2])
			ref.end = mo.TupleToOption(end, endErr == nil && end >= start)
		}
	}
	return ref
}

func answerTargets(markdown string) []string {
	if !strings.ContainsAny(markdown, "[<") {
		return nil
	}
	source := []byte(markdown)
	parser := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()
	doc := parser.Parse(text.NewReader(source))
	var targets []string
	// The visitor never returns an error.
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch link := node.(type) {
		case *ast.Link:
			dest := html.UnescapeString(string(util.UnescapePunctuations(link.Destination)))
			targets = append(targets, dest)
		case *ast.AutoLink:
			if target := string(link.URL(source)); link.AutoLinkType == ast.AutoLinkURL && fileURI(target) {
				targets = append(targets, target)
			}
		}
		return ast.WalkContinue, nil
	})
	return targets
}

func promptTargets(prompt string) []string {
	var targets []string
	for field := range strings.FieldsFuncSeq(prompt, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("<>'\"`)]\ufeff", r)
	}) {
		if match := promptURI.FindStringSubmatch(field); match != nil {
			targets = append(targets, strings.TrimRight(match[1], ".,;!?:"))
		}
	}
	return targets
}

func toolTargets(key, value string) []string {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	candidates := argumentValues(key, value)
	var targets []string
	for _, candidate := range candidates {
		if candidate != "" && candidate != `""` && len(candidate) <= maxToolPathBytes &&
			!strings.ContainsAny(candidate, "\r\n*") {
			targets = append(targets, candidate)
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

func argumentValues(key, raw string) []string {
	value := strings.TrimSpace(raw)
	multiline := strings.ContainsAny(raw, "\r\n")
	if multiline && !strings.HasPrefix(value, "[") {
		return nil
	}
	if fileURI(value) {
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
