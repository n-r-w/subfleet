// Package fileref extracts and resolves local file references without filesystem access.
package fileref

import (
	"iter"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	slashpath "path"

	"github.com/samber/mo"
)

// URI, host, home-prefix, and length constants for file reference parsing.
const (
	fileScheme    = "file://"
	localFileHost = "localhost"
	homePrefix    = "~/"
	// MaxPathBytes bounds candidates from plain text and tool arguments.
	MaxPathBytes = 4096
)

// Regular expressions matching literal spans, file URIs, excluded schemes, and line locators.
var (
	delimitedSpan = regexp.MustCompile(`"[^"\r\n]*"|` + "`[^`\\r\\n]*`")
	plainURI      = regexp.MustCompile(`(?:^|[^A-Za-z0-9+.-])((?i:file://).+)`)
	otherScheme   = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+.\-]*://|mailto:|javascript:|data:|tel:|about:)`)
	fragmentLine  = regexp.MustCompile(`(?i)^L(\d+)(?:C\d+)?(?:[-–—]L?(\d+)(?:C\d+)?)?$`)
	suffixLine    = regexp.MustCompile(`:(\d+)(?::\d+|[-–—](\d+))?$`)
)

// Ref is a resolved local path and optional line range.
type Ref struct {
	// Path is the cleaned absolute local filesystem path.
	Path string
	// Start holds the optional 1-based starting line number.
	Start mo.Option[int]
	// End holds the optional 1-based inclusive ending line number when >= Start.
	End mo.Option[int]
}

// Target distinguishes Markdown destinations from literal paths.
type Target struct {
	// Raw is the unparsed target string extracted from text or Markdown.
	Raw string
	// Markdown reports whether Raw should be decoded using Markdown URI rules.
	Markdown bool
}

// Resolve yields each distinct local target once in encounter order.
func Resolve(targets []Target, dir, homeDir string) iter.Seq2[string, Ref] {
	return func(yield func(string, Ref) bool) {
		seen := make(map[string]bool)
		for _, target := range targets {
			if seen[target.Raw] {
				continue
			}
			seen[target.Raw] = true
			parse := parseRawFileRef
			if target.Markdown {
				parse = parseMarkdownFileRef
			}
			ref := parse(target.Raw, dir, homeDir)
			if ref.Path != "" && !yield(target.Raw, ref) {
				return
			}
		}
	}
}

// IsFileURI reports whether raw starts with the file scheme.
func IsFileURI(raw string) bool {
	return len(raw) >= len(fileScheme) && strings.EqualFold(raw[:len(fileScheme)], fileScheme)
}

// parseMarkdownFileRef parses a Markdown link destination or file URI into a local Ref.
func parseMarkdownFileRef(raw, cwd, homeDir string) Ref {
	if IsFileURI(raw) {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, localFileHost) ||
			!filepath.IsAbs(u.Path) {
			return Ref{}
		}
		return resolveRef(u.Path, u.Fragment, cwd, homeDir, false)
	}
	path, fragment, _ := strings.Cut(markdownPath(raw), "#")
	path, _, _ = strings.Cut(path, "?")
	return resolveRef(path, fragment, cwd, homeDir, true)
}

// parseRawFileRef parses a plain-text path or file URI without percent-decoding literal paths.
func parseRawFileRef(raw, cwd, homeDir string) Ref {
	if IsFileURI(raw) {
		return parseMarkdownFileRef(raw, cwd, homeDir)
	}
	path, fragment := rawPathParts(raw)
	return resolveRef(path, fragment, cwd, homeDir, false)
}

// rawPathParts splits off a #L... fragment when present, preserving literal '#' in filenames.
func rawPathParts(raw string) (path, lineFragment string) {
	if last := strings.LastIndex(raw, "#"); last >= 0 && fragmentLine.MatchString(raw[last+1:]) {
		return raw[:last], raw[last+1:]
	}
	return raw, ""
}

// splitLocator extracts a line locator from fragment or a trailing :line suffix on path.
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

// resolveRef validates schemes, decodes optional escapes, resolves paths, and populates line bounds.
func resolveRef(path, fragment, cwd, homeDir string, decode bool) Ref {
	if strings.HasPrefix(path, "//") || otherScheme.MatchString(path) {
		return Ref{}
	}
	path, match := splitLocator(path, fragment)
	if decode {
		if decoded, err := url.PathUnescape(path); err == nil {
			path = decoded
		}
	}
	if path == "" || strings.ContainsRune(path, 0) {
		return Ref{}
	}
	resolved := resolvePath(path, cwd, homeDir)
	if resolved == "" {
		return Ref{}
	}
	ref := Ref{
		Path:  resolved,
		Start: mo.None[int](),
		End:   mo.None[int](),
	}
	if match != nil {
		start, err := strconv.Atoi(match[1])
		if err == nil && start > 0 {
			ref.Start = mo.Some(start)
			end, endErr := strconv.Atoi(match[2])
			ref.endFromMatch(end, endErr == nil && end >= start)
		}
	}
	return ref
}

// endFromMatch records End only when the parsed end line is valid and not before Start.
func (r *Ref) endFromMatch(end int, valid bool) {
	r.End = mo.TupleToOption(end, valid)
}

// resolvePath resolves home-relative, absolute, or cwd-relative paths without filesystem access.
func resolvePath(path, cwd, homeDir string) string {
	if rel, ok := strings.CutPrefix(path, homePrefix); ok {
		if !filepath.IsAbs(homeDir) {
			return ""
		}
		return filepath.Clean(filepath.Join(homeDir, rel))
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	if !filepath.IsAbs(cwd) {
		return ""
	}
	return filepath.Clean(filepath.Join(cwd, path))
}

// PlainTargets excludes fenced and indented examples from plain text.
func PlainTargets(prompt string) []Target {
	var targets []Target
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

// appendPlainTargets appends extracted plain-text file references as non-Markdown targets.
func appendPlainTargets(targets []Target, input string) []Target {
	for _, raw := range extractPlainFileRefs(input) {
		targets = append(targets, Target{
			Raw:      raw,
			Markdown: false,
		})
	}
	return targets
}

// extractPlainFileRefs collects delimited candidates and bare references in encounter order.
func extractPlainFileRefs(input string) []string {
	var targets []string
	start := 0
	for _, span := range delimitedSpan.FindAllStringIndex(input, -1) {
		targets = appendBareFileRefs(targets, input[start:span[0]])
		inner := input[span[0]+1 : span[1]-1]
		if delimitedFilePath(inner) || IsFileURI(inner) {
			targets = append(targets, inner)
		}
		// A quoted command can contain real references even when it is not itself a file.
		if strings.ContainsFunc(inner, unicode.IsSpace) {
			targets = appendBareFileRefs(targets, inner)
		}
		start = span[1]
	}
	return appendBareFileRefs(targets, input[start:])
}

// appendBareFileRefs scans individual tokens using the stricter unquoted path rules.
func appendBareFileRefs(targets []string, input string) []string {
	for field := range strings.FieldsFuncSeq(input, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("<>'\"`\ufeff", r)
	}) {
		if match := plainURI.FindStringSubmatch(field); match != nil {
			targets = append(targets, trimFileToken(match[1]))
		} else if candidate := trimFileToken(field); plainFilePath(candidate) {
			targets = append(targets, candidate)
		}
	}
	return targets
}

// trimFileToken strips sentence punctuation and unmatched closing delimiters without losing balanced brackets.
func trimFileToken(token string) string {
	const punctuation = ".,;!?:"
	const opening, closing = "([{", ")]}"
	token = strings.TrimRight(strings.TrimLeft(token, "({"), punctuation)
	var extra [len(closing)]int
	var counted [len(closing)]bool
	for token != "" {
		i := strings.IndexByte(closing, token[len(token)-1])
		if i < 0 {
			break
		}
		if !counted[i] {
			extra[i] = strings.Count(token, closing[i:i+1]) - strings.Count(token, opening[i:i+1])
			counted[i] = true
		}
		if extra[i] <= 0 {
			break
		}
		extra[i]--
		token = strings.TrimRight(token[:len(token)-1], punctuation)
	}
	return token
}

// literalPathCandidate applies lexical path limits shared by bare and delimited references.
func literalPathCandidate(candidate string) bool {
	return candidate != "" && len(candidate) <= MaxPathBytes && !strings.ContainsAny(candidate, "\x00\r\n*?{}") &&
		!strings.Contains(candidate, "...") && !strings.HasPrefix(candidate, "//") &&
		!strings.Contains(candidate, "://") && !otherScheme.MatchString(candidate)
}

// delimitedFilePath accepts explicit local file candidates regardless of extension or token separators.
func delimitedFilePath(candidate string) bool {
	if !literalPathCandidate(candidate) {
		return false
	}
	basePath, _ := splitLocator(rawPathParts(candidate))
	return filePathBase(basePath) != ""
}

// plainFilePath applies filename and locator heuristics to unquoted references.
func plainFilePath(candidate string) bool {
	if !literalPathCandidate(candidate) || strings.HasPrefix(candidate, "#") {
		return false
	}
	basePath, locator := splitLocator(rawPathParts(candidate))
	return eligibleFilePath(basePath, locator != nil)
}

// filePathBase returns the last segment of a non-directory file candidate.
func filePathBase(path string) string {
	if path == "" || strings.HasSuffix(path, "/") {
		return ""
	}
	base := slashpath.Base(path)
	if base == "." || base == ".." {
		return ""
	}
	return base
}

// eligibleFilePath rejects domain-like prefixes before checking file names and locators.
func eligibleFilePath(basePath string, hasLocator bool) bool {
	base := filePathBase(basePath)
	if base == "" {
		return false
	}
	first, _, hasSlash := strings.Cut(basePath, "/")
	switch strings.ToLower(slashpath.Ext(first)) {
	case ".com", ".org", ".net", ".io", ".dev", ".edu", ".gov":
		return false
	}
	if hasLocator && hasSlash && (first != "" || strings.Count(basePath, "/") >= 2) {
		return true
	}
	return knownFileName(base)
}

// imageExtension reports whether ext is a supported local image file extension.
func imageExtension(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg":
		return true
	}
	return false
}

// knownFileName reports whether base matches a recognized filename or file extension.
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
		".css", ".scss", ".less", ".sass", ".vue", ".svelte", ".ico", ".pdf",
		".docx", ".xlsx", ".pptx", ".zip", ".tar", ".gz", ".bz2", ".xz",
		".7z", ".rar", ".wasm", ".db", ".sqlite", ".sqlite3", ".mod", ".sum", ".rst", ".adoc", ".tex",
		".mk", ".cmake", ".nix", ".tf", ".hcl":
		return len(base) > len(ext)
	}
	return len(base) > len(ext) && imageExtension(ext)
}
