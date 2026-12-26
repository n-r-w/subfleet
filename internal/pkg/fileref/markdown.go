package fileref

import (
	"html"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Match whole tags so quoted '>' or src-like text in another attribute cannot end a tag early.
var (
	htmlTags  = regexp.MustCompile(`(?is)<!--.*?-->|<(/?)([a-z][a-z0-9:-]*)(?:[^"'<>]|"[^"]*"|'[^']*')*>`)
	uriScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	imageSrc  = regexp.MustCompile(`(?i)"[^"]*"|'[^']*'|\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

// MarkdownTargets collects local file references and embedded images in answers and documents.
func MarkdownTargets(markdown string) []Target {
	source := []byte(markdown)
	parser := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()
	doc := parser.Parse(text.NewReader(source))
	var targets []Target
	depth := 0
	// The visitor never returns an error.
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if _, link := node.(*ast.Link); link {
				depth = max(0, depth-1)
			}
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			return ast.WalkSkipChildren, nil
		case *ast.RawHTML:
			targets, depth = scanHTML(n.Segments.Value(source), targets, depth)
		case *ast.HTMLBlock:
			targets, depth = scanHTML(n.Lines().Value(source), targets, depth)
		case *ast.Image:
			if target := destination(n.Destination); localImage(target.Raw) {
				targets = append(targets, target)
			}
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			if depth == 0 {
				targets = append(targets, destination(n.Destination))
			}
			// Visit images inside linked badges without scanning the link label.
			depth++
		case *ast.AutoLink, *ast.CodeSpan, *ast.Text:
			if depth == 0 {
				targets = appendInline(targets, node, source)
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return targets
}

// appendInline extracts targets from inline Markdown autolinks, code spans, and text runs.
func appendInline(targets []Target, node ast.Node, source []byte) []Target {
	switch n := node.(type) {
	case *ast.AutoLink:
		if target := string(n.URL(source)); n.AutoLinkType == ast.AutoLinkURL &&
			(IsFileURI(target) || markdownPath(target) != target) {
			return append(targets, Target{
				Raw:      target,
				Markdown: true,
			})
		}
	case *ast.CodeSpan:
		span := strings.TrimSpace(textRun(n.FirstChild(), source))
		if delimitedFilePath(span) || IsFileURI(span) {
			targets = append(targets, Target{
				Raw:      span,
				Markdown: false,
			})
		}
		return appendPlainTargets(targets, span)
	case *ast.Text:
		if _, adjacent := n.PreviousSibling().(*ast.Text); !adjacent {
			return appendPlainTargets(targets, textRun(n, source))
		}
	}
	return targets
}

// destination unescapes a Markdown link or image destination into a Target.
func destination(raw []byte) Target {
	return Target{
		Raw:      html.UnescapeString(string(util.UnescapePunctuations(raw))),
		Markdown: true,
	}
}

// scanHTML tracks anchor nesting depth and extracts local img src targets from raw HTML.
func scanHTML(data []byte, targets []Target, depth int) (updated []Target, linkDepth int) {
	for _, tag := range htmlTags.FindAllSubmatch(data, -1) {
		switch strings.ToLower(string(tag[2])) {
		case "a":
			if len(tag[1]) > 0 {
				depth = max(0, depth-1)
			} else if !strings.HasSuffix(string(tag[0]), "/>") {
				depth++
			}
		case "img":
			if src := localImageSource(tag[0]); src != "" {
				targets = append(targets, Target{
					Raw:      src,
					Markdown: true,
				})
			}
		}
	}
	return targets, depth
}

// markdownPath strips a scheme only before a single slash, leaving authority URLs intact.
func markdownPath(raw string) string {
	scheme := uriScheme.FindString(raw)
	path := raw[len(scheme):]
	if strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") {
		return path
	}
	return raw
}

// localImage accepts file URIs, scheme-prefixed absolute paths and schemeless paths.
func localImage(src string) bool {
	return IsFileURI(src) || !uriScheme.MatchString(markdownPath(src))
}

// localImageSource returns the first local image src attribute value from an img HTML tag.
func localImageSource(tag []byte) string {
	for _, match := range imageSrc.FindAllSubmatch(tag, -1) {
		if match[1] == nil && match[2] == nil {
			continue
		}
		src := strings.TrimSpace(html.UnescapeString(string(match[1]) + string(match[2])))
		path, _, _ := strings.Cut(src, "#")
		path, _, _ = strings.Cut(path, "?")
		if localImage(src) && imageExtension(strings.ToLower(filepath.Ext(path))) {
			return src
		}
		break
	}
	return ""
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
