package webmonitor

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"html"
	"net/url"
	slashpath "path"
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
	fileScheme    = "file://"
	localFileHost = "localhost"
	maxPathBytes  = 4096
)

var (
	plainURI     = regexp.MustCompile(`(?:^|[^A-Za-z0-9+.-])((?i:file://).+)`)
	otherScheme  = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+.\-]*://|mailto:|javascript:|data:|tel:|about:)`)
	fragmentLine = regexp.MustCompile(`(?i)^L(\d+)(?:C\d+)?(?:-L?(\d+)(?:C\d+)?)?$`)
	suffixLine   = regexp.MustCompile(`:(\d+)(?::\d+|-(\d+))?$`)
)

type fileRef struct {
	path  string
	start mo.Option[int]
	end   mo.Option[int]
}

type fileTarget struct {
	raw      string
	markdown bool
}

func fileLinks(
	targets []fileTarget,
	sessionID, cwd string,
	grants FileGrantIssuer,
) []webcontroller.TranscriptFileLink {
	if len(targets) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(targets))
	var links []webcontroller.TranscriptFileLink
	for _, target := range targets {
		if seen[target.raw] {
			continue
		}
		seen[target.raw] = true
		parse := parseToolArgFileRef
		if target.markdown {
			parse = parseMarkdownFileRef
		}
		ref := parse(target.raw, cwd)
		if ref.path == "" {
			continue
		}
		token := grants.IssueGrant(sessionID, ref.path)
		if token != "" {
			links = append(links, webcontroller.TranscriptFileLink{
				RawTarget: target.raw,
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
	path, fragment := rawPathParts(raw)
	return resolveRef(path, fragment, cwd, false)
}

func rawPathParts(raw string) (path, lineFragment string) {
	if name, fragment, ok := strings.Cut(raw, "#"); ok && fragmentLine.MatchString(fragment) {
		return name, fragment
	}
	return raw, ""
}

func splitLocator(path, fragment string) (basePath string, locator []string) {
	match := fragmentLine.FindStringSubmatch(fragment)
	if match == nil {
		match = suffixLine.FindStringSubmatch(path)
		if match != nil {
			path = strings.TrimSuffix(path, match[0])
		}
	}
	return path, match
}

func resolveRef(path, fragment, cwd string, decode bool) fileRef {
	if strings.HasPrefix(path, "//") || otherScheme.MatchString(path) {
		return fileRef{}
	}
	path, match := splitLocator(path, fragment)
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

func answerTargets(markdown string) []fileTarget {
	source := []byte(markdown)
	parser := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()
	doc := parser.Parse(text.NewReader(source))
	var targets []fileTarget
	// The visitor never returns an error.
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.Image:
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			dest := html.UnescapeString(string(util.UnescapePunctuations(n.Destination)))
			targets = append(targets, fileTarget{
				raw:      dest,
				markdown: true,
			})
			return ast.WalkSkipChildren, nil
		case *ast.AutoLink:
			if target := string(n.URL(source)); n.AutoLinkType == ast.AutoLinkURL && fileURI(target) {
				targets = append(targets, fileTarget{
					raw:      target,
					markdown: true,
				})
			}
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			targets = appendPlainTargets(targets, textRun(n.FirstChild(), source))
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			if _, adjacent := n.PreviousSibling().(*ast.Text); !adjacent {
				targets = appendPlainTargets(targets, textRun(n, source))
			}
		}
		return ast.WalkContinue, nil
	})
	return targets
}

// Goldmark can split a single path (for example [id]/page.tsx) across text siblings.
func textRun(first ast.Node, source []byte) string {
	var run strings.Builder
	for n, ok := first.(*ast.Text); ok; n, ok = n.NextSibling().(*ast.Text) {
		run.Write(n.Value(source))
		if n.SoftLineBreak() || n.HardLineBreak() {
			run.WriteByte('\n')
		}
	}
	return run.String()
}

// Prompts remain plain text, but fenced and indented examples are not references.
func promptTargets(prompt string) []fileTarget {
	var targets []fileTarget
	var fence string
	for line := range strings.Lines(prompt) {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
			continue
		}
		targets = appendPlainTargets(targets, line)
	}
	return targets
}

func appendPlainTargets(targets []fileTarget, input string) []fileTarget {
	for _, raw := range extractPlainFileRefs(input) {
		targets = append(targets, fileTarget{
			raw:      raw,
			markdown: false,
		})
	}
	return targets
}

func extractPlainFileRefs(input string) []string {
	var targets []string
	for field := range strings.FieldsFuncSeq(input, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("<>'\"`\ufeff", r)
	}) {
		if match := plainURI.FindStringSubmatch(field); match != nil {
			uri := trimFileToken(match[1])
			if strings.HasPrefix(match[0], "[") {
				uri = strings.TrimSuffix(uri, "]")
			}
			targets = append(targets, uri)
		} else if candidate := trimFileToken(field); plainFilePath(candidate) {
			targets = append(targets, candidate)
		}
	}
	return targets
}

func trimFileToken(token string) string {
	token = strings.TrimLeft(token, "(")
	const punctuation = ".,;!?:"
	token = strings.TrimRight(token, punctuation)
	if strings.HasSuffix(token, ")") {
		extra := strings.Count(token, ")") - strings.Count(token, "(")
		for extra > 0 && strings.HasSuffix(token, ")") {
			token = strings.TrimRight(token[:len(token)-1], punctuation)
			extra--
		}
	}
	return token
}

func plainFilePath(candidate string) bool {
	if candidate == "" || len(candidate) > maxPathBytes || strings.ContainsAny(candidate, "\x00*?{}") ||
		strings.Contains(candidate, "...") || strings.HasPrefix(candidate, "//") || strings.HasPrefix(candidate, "#") ||
		strings.Contains(candidate, "://") || otherScheme.MatchString(candidate) {
		return false
	}
	basePath, locator := splitLocator(rawPathParts(candidate))
	return eligibleFilePath(basePath, locator != nil)
}

func eligibleFilePath(basePath string, hasLocator bool) bool {
	if basePath == "" || strings.HasSuffix(basePath, "/") {
		return false
	}
	base := slashpath.Base(basePath)
	if base == "." || base == ".." {
		return false
	}
	first, _, _ := strings.Cut(basePath, "/")
	switch strings.ToLower(slashpath.Ext(first)) {
	case ".com", ".org", ".net", ".io", ".dev", ".edu", ".gov":
		return false
	}
	if first == "" && hasLocator && strings.Count(basePath, "/") >= 2 {
		return true
	}
	return knownFileName(base)
}

func knownFileName(base string) bool {
	switch base {
	case "Makefile", "Dockerfile", "go.mod", "go.sum":
		return true
	}
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".md", ".markdown", ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts",
		".py", ".rs", ".c", ".h", ".cpp", ".hpp", ".cc", ".hh", ".java", ".kt", ".kts", ".rb", ".php",
		".sh", ".bash", ".zsh", ".fish", ".ps1", ".bat", ".swift", ".scala", ".lua", ".sql", ".json",
		".jsonc", ".yaml", ".yml", ".toml", ".ini", ".conf", ".cfg", ".env", ".lock", ".diff", ".patch",
		".txt", ".log", ".csv", ".tsv", ".tsp", ".proto", ".graphql", ".html", ".htm", ".xml", ".xhtml",
		".css", ".scss", ".less", ".sass", ".vue", ".svelte", ".png", ".jpg", ".jpeg", ".gif", ".webp",
		".avif", ".svg", ".ico", ".pdf", ".docx", ".xlsx", ".pptx", ".zip", ".tar", ".gz", ".bz2", ".xz",
		".7z", ".rar", ".wasm", ".db", ".sqlite", ".sqlite3", ".mod", ".sum", ".rst", ".adoc", ".tex",
		".mk", ".cmake", ".nix", ".tf", ".hcl":
		return len(base) > len(ext)
	}
	return false
}

func toolTargets(key, value string) []fileTarget {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	candidates := argumentValues(key, value)
	var targets []fileTarget
	for _, candidate := range candidates {
		if candidate != "" && candidate != `""` && len(candidate) <= maxPathBytes &&
			!strings.ContainsAny(candidate, "\r\n*") {
			targets = append(targets, fileTarget{
				raw:      candidate,
				markdown: false,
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
