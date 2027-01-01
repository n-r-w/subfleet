// Package codenav resolves syntax-backed symbols over admitted source snapshots.
package codenav

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// Limits apply independently to one parse, one request and the shared revision cache.
const (
	maxFile  = 512 << 10
	maxBytes = 16 << 20
	maxFiles = 4096
	maxNames = 600000
)

// revision identifies an immutable admitted dependency, never the active editor overlay.
type revision struct {
	root string            // Checkout identity.
	path string            // Admitted absolute path.
	hash [sha256.Size]byte // Digest of logical source.
}

// Engine shares only completed syntax summaries; every request reconstructs visibility.
type Engine struct {
	mu    sync.Mutex             // Protects cache and its budget.
	cache map[revision]*document // Syntax by verified snapshot.
	bytes int                    // Total input size retained by the cache.
	names int                    // Total occurrences retained by the cache.
}

// Compile-time check against the application port.
var _ nav.Engine = (*Engine)(nil)

// New creates an empty, lazy navigation engine.
func New() *Engine {
	return &Engine{
		mu:    sync.Mutex{},
		cache: make(map[revision]*document),
		bytes: 0,
		names: 0,
	}
}

// Navigate indexes the current revision first, then visits compatible admitted neighbors.
func (e *Engine) Navigate(ctx context.Context, q nav.Query) (nav.Result, error) {
	if err := ctx.Err(); err != nil {
		return nav.Result{}, err
	}
	lang := language(q.Path)
	if lang == "" {
		return nav.Result{
			Unavailable: true,
			Truncated:   false,
			Locations:   nil,
		}, nil
	}
	result := nav.Result{}
	if len(q.Text) > maxFile {
		result.Truncated = true
		return result, nil
	}
	current, err := parse(ctx, q.Root, q.Path, q.Text, lang)
	if err != nil {
		return result, err
	}
	result.Truncated = current.partial
	selected := current.at(q.Line, q.Character)
	if selected == nil {
		return result, nil
	}
	// Only a complete lexical binding settles a definition independently of the workspace.
	localCost := 0
	if !q.References && !current.partial && selected.qualifier == "" {
		localCost = len(current.defs[selected.name])
		if decl, ok := current.local(selected.name, selected.offset); ok {
			target := symbol{
				doc:     current,
				opening: q.Path,
				decl:    decl,
			}
			result.Locations = []nav.Location{target.location()}
			return result, ctx.Err()
		}
	}
	routes := admissions{q.Path: {q.Path}}
	docs, limited, err := e.workspace(ctx, q, current, routes)
	if err != nil {
		return nav.Result{}, err
	}
	result.Truncated = result.Truncated || limited
	idx := newIndex(docs, routes)
	idx.remaining -= localCost
	result.Locations = idx.resolve(ctx, docs, selected, q.References)
	result.Truncated = result.Truncated || idx.remaining < 0
	return result, ctx.Err()
}

// candidatePaths restricts unrooted host grants to explicit dependency paths.
func candidatePaths(ctx context.Context, q nav.Query, current *document) (paths []string, truncated bool, err error) {
	paths = current.explicitPaths()
	if q.Root != "" {
		listed, limited, listErr := q.Files.Paths(ctx)
		if listErr != nil {
			return nil, false, listErr
		}
		truncated = limited
		slices.Sort(listed)
		paths = append(paths, listed...)
	}
	return paths, truncated, nil
}

// admissions maps each physical document to the spellings admitted in this request.
type admissions map[string][]string

// add reports whether this document needs parsing. Prefer an independently
// admitted direct path for references, regardless of import order.
func (a admissions) add(snapshot nav.Snapshot, path, lang string) bool {
	if family(language(snapshot.Path)) != lang {
		return false
	}
	prior := a[snapshot.Path]
	if path == snapshot.Path {
		a[path] = append([]string{path}, prior...)
	} else {
		a[snapshot.Path] = append(prior, path)
	}
	return len(prior) == 0
}

// workspace checks each unique compatible candidate once, before consulting the revision cache.
func (e *Engine) workspace(
	ctx context.Context,
	q nav.Query,
	current *document,
	routes admissions,
) ([]*document, bool, error) {
	paths, truncated, err := candidatePaths(ctx, q, current)
	if err != nil {
		return nil, false, err
	}
	docs := []*document{current}
	seen := map[string]bool{q.Path: true}
	size, names := len(q.Text), len(current.words)
	for _, path := range paths {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr
		}
		if seen[path] || family(language(path)) != current.lang {
			continue
		}
		if len(seen) >= maxFiles || size >= maxBytes || names >= maxNames {
			truncated = true
			break
		}
		seen[path] = true
		snapshot, readErr := q.Files.Read(ctx, path)
		if readErr != nil || !routes.add(snapshot, path, current.lang) {
			continue
		}
		text := snapshot.Text
		size += len(text)
		if len(text) > maxFile || size > maxBytes {
			truncated = true
			continue
		}
		doc, parseErr := e.dependency(ctx, q.Root, snapshot.Path, text)
		if parseErr != nil {
			return nil, false, parseErr
		}
		truncated = truncated || doc.partial
		names += len(doc.words)
		docs = append(docs, doc)
	}
	// Direct imports get priority for the budget but not for display ordering.
	slices.SortFunc(docs[1:], func(a, b *document) int { return strings.Compare(a.path, b.path) })

	return docs, truncated, ctx.Err()
}

// dependency checks content on every read so changes and admission revocation apply immediately.
func (e *Engine) dependency(ctx context.Context, root, path, text string) (*document, error) {
	key := revision{
		root: root,
		path: path,
		hash: sha256.Sum256([]byte(text)),
	}
	e.mu.Lock()
	cached := e.cache[key]
	e.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	doc, err := parse(ctx, root, path, text, language(path))
	if err != nil || doc.partial {
		return doc, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cache[key] == nil {
		if len(e.cache) >= maxFiles || e.bytes+len(text) > maxBytes || e.names+len(doc.words) > maxNames {
			clear(e.cache)
			e.bytes = 0
			e.names = 0
		}
		e.cache[key] = doc
		e.bytes += len(text)
		e.names += len(doc.words)
	}
	return doc, nil
}

// Grammar names match the subset embedded in the binary.
const (
	golang     = "go"
	python     = "python"
	rust       = "rust"
	javascript = "javascript"
	typescript = "typescript"
	tsx        = "tsx"
)

// scriptGrammars maps every supported JS-family module suffix to its embedded parser.
func scriptGrammars() map[string]string {
	return map[string]string{
		jsExtension: javascript, jsxExtension: javascript, mjsExtension: javascript, cjsExtension: javascript,
		tsExtension: typescript, mtsExtension: typescript, ctsExtension: typescript, tsxExtension: tsx,
	}
}

// language restricts parser selection to supported extensions, including JSX in JavaScript.
func language(path string) string {
	ext := filepath.Ext(path)
	switch ext {
	case goExtension:
		return golang
	case pythonExtension:
		return python
	case rustExtension:
		return rust
	}
	return scriptGrammars()[ext]
}

// family allows JS and TS modules to import one another.
func family(lang string) string {
	if lang == typescript || lang == tsx {
		return javascript
	}
	return lang
}
