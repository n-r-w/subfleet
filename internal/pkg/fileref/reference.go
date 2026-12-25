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

// Regular expressions matching plain-text file URIs, excluded schemes, and line locators.
var (
	plainURI     = regexp.MustCompile(`(?:^|[^A-Za-z0-9+.-])((?i:file://).+)`)
	otherScheme  = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+.\-]*://|mailto:|javascript:|data:|tel:|about:)`)
	fragmentLine = regexp.MustCompile(`(?i)^L(\d+)(?:C\d+)?(?:[-–—]L?(\d+)(?:C\d+)?)?$`)
	suffixLine   = regexp.MustCompile(`:(\d+)(?::\d+|[-–—](\d+))?$`)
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
	if name, fragment, ok := strings.Cut(raw, "#"); ok && fragmentLine.MatchString(fragment) {
		return name, fragment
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

// extractPlainFileRefs tokenizes input and returns candidate file URIs and recognized local paths.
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

// trimFileToken strips surrounding sentence punctuation and unmatched parentheses from a candidate token.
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

// plainFilePath reports whether candidate passes structural filters for a local file reference.
func plainFilePath(candidate string) bool {
	if candidate == "" || len(candidate) > MaxPathBytes || strings.ContainsAny(candidate, "\x00*?{}") ||
		strings.Contains(candidate, "...") || strings.HasPrefix(candidate, "//") || strings.HasPrefix(candidate, "#") ||
		strings.Contains(candidate, "://") || otherScheme.MatchString(candidate) {
		return false
	}
	basePath, locator := splitLocator(rawPathParts(candidate))
	return eligibleFilePath(basePath, locator != nil)
}

// eligibleFilePath rejects directories, dot segments, and domain-like prefixes before checking file names.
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
	if hasLocator && ((first == "" && strings.Count(basePath, "/") >= 2) ||
		(first == "~" && strings.Count(basePath, "/") >= 1)) {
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
