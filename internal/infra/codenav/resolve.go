package codenav

import (
	"context"
	"path/filepath"
	"strings"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// symbol identifies a declaration in one admitted snapshot.
type symbol struct {
	opening string      // Route selected for this declaration.
	doc     *document   // Containing module.
	decl    declaration // Binding within the module.
}

// location is the identity shared by both navigation operations.
func (s symbol) location() nav.Location { return s.doc.words[s.decl.word].location(s.doc.path) }

// index groups module-level symbols by public name for cross-file lookup.
type index struct {
	routes    admissions          // Admitted spellings per physical file, direct path first when available.
	byName    map[string][]symbol // Visible top-level names, in document order.
	remaining int                 // Comparisons left for ambiguous or heavily shadowed bindings.
}

// maxComparisons bounds the product of reference count and candidates per lookup.
const maxComparisons = 4_000_000

// newIndex collects each module declaration once, independent of the number of uses.
func newIndex(docs []*document, routes admissions) *index {
	idx := &index{
		routes:    routes,
		byName:    make(map[string][]symbol),
		remaining: maxComparisons,
	}
	for _, doc := range docs {
		for local, defs := range doc.defs {
			for _, d := range defs {
				if d.scope.IsSome() {
					continue
				}
				names := d.exported
				if len(names) == 0 {
					names = []string{local}
				}
				for _, name := range names {
					idx.byName[name] = append(idx.byName[name], symbol{
						doc:     doc,
						opening: routes[doc.path][0],
						decl:    d,
					})
				}
			}
		}
	}
	return idx
}

// resolve matches uses by declaration identity rather than identifier spelling alone.
func (idx *index) resolve(ctx context.Context, docs []*document, selected *occurrence, references bool) []nav.Location {
	targets := idx.lookup(docs[0], *selected)
	if len(targets) == 0 {
		return nil
	}
	if !references {
		out := make([]nav.Location, 0, len(targets))
		for _, target := range targets {
			loc := target.location()
			loc.OpeningPath = target.opening
			out = append(out, loc)
		}
		return out
	}
	wanted := make(map[nav.Location]bool)
	names := make(map[string]bool)
	var out []nav.Location
	for _, target := range targets {
		wanted[target.location()] = true
		names[target.doc.words[target.decl.word].name] = true
		for _, name := range target.decl.exported {
			names[name] = true
		}
	}
	for _, doc := range docs {
		for _, w := range doc.words {
			if !names[w.name] {
				b, ok := doc.importAt(w.name, w.offset)
				if !ok || !names[b.member] {
					continue
				}
			}
			loc := w.location(doc.path)
			if wanted[loc] {
				continue
			}
			if ctx.Err() != nil || idx.remaining < 0 {
				return out
			}
			if idx.references(doc, w, wanted) {
				loc.OpeningPath = idx.routes[doc.path][0]
				out = append(out, loc)
			}
		}
	}
	return out
}

// references tests a single occurrence once even when several alternatives match.
func (idx *index) references(doc *document, w occurrence, wanted map[nav.Location]bool) bool {
	for _, candidate := range idx.lookup(doc, w) {
		if wanted[candidate.location()] {
			return true
		}
	}
	return false
}

// lookup prioritizes local bindings, then imported names or same-package symbols.
func (idx *index) lookup(doc *document, w occurrence) []symbol {
	// The qualifier may be inspected both for shadowing and for a receiver type.
	const qualifierLookups = 2
	idx.remaining -= len(doc.defs[w.name]) + qualifierLookups*len(doc.defs[w.qualifier])
	if idx.remaining < 0 {
		return nil
	}
	if w.literalKey {
		if typ, ok := doc.local(w.qualifier, w.offset); ok && typ.mapType {
			w.qualifier = ""
			w.literalKey = false
		}
	}
	if w.qualifier == "" {
		if d, ok := doc.local(w.name, w.offset); ok {
			return []symbol{{doc: doc, decl: d, opening: idx.routes[doc.path][0]}}
		}
		if b, ok := doc.importAt(w.name, w.offset); ok {
			return idx.imported(doc, b, b.member)
		}
		return idx.member(doc, w)
	}
	b, ok := doc.importAt(w.qualifier, w.offset)
	if !ok {
		return idx.member(doc, w)
	}
	if _, shadow := doc.local(w.qualifier, w.offset); shadow {
		return idx.member(doc, w)
	}
	if b.member == "" {
		return idx.imported(doc, b, w.name)
	}
	// A member import can name a class or a child module.
	matches := idx.importedMethods(doc, b, w.name)
	if doc.lang == python || doc.lang == rust {
		matches = append(matches, idx.imported(doc, b.childModule(), w.name)...)
	}
	return matches
}

// member follows annotations through aliases before attempting a dynamic receiver.
func (idx *index) member(doc *document, w occurrence) []symbol {
	hint := w.qualifier
	known := w.literalKey
	d, ok := doc.local(w.qualifier, w.offset)
	if !known && !ok && doc.lang == golang && w.qualifier != "" {
		// Package variables can be declared in a sibling with its own file-local imports.
		if vars := idx.methods(doc, w.qualifier, "", binding{}, true); len(vars) == 1 {
			doc, d = vars[0].doc, vars[0].decl
		}
	}
	if !known && d.hint != "" {
		hint = d.hint
		known = true
		if b, found := doc.importAt(hint, w.offset); found && b.member != "" {
			return idx.importedMethods(doc, b, w.name)
		}
	}
	if prefix, typ, qualified := strings.Cut(hint, "."); qualified {
		if b, found := doc.importAt(prefix, w.offset); found {
			return idx.methods(doc, w.name, typ, b, true)
		}
	}
	return idx.methods(doc, w.name, hint, binding{}, known)
}

// match selects only a spelling admitted for this request, without modifying cached documents.
func (idx *index) match(from *document, b binding, candidate *symbol) bool {
	paths := idx.routes[candidate.doc.path]
	// candidates already charged one comparison for this document.
	idx.remaining -= len(paths) - 1
	if idx.remaining < 0 {
		return false
	}
	for _, path := range paths {
		if b.matches(from, path, candidate.doc.pkg) {
			candidate.opening = path
			return true
		}
	}
	return false
}

// imported returns all matching module exports, preserving source order.
func (idx *index) imported(doc *document, b binding, name string) []symbol {
	var found []symbol
	for _, candidate := range idx.candidates(name) {
		// Private script names are indexed for local lookup only.
		if candidate.doc.lang == javascript && len(candidate.decl.exported) == 0 {
			continue
		}
		if candidate.decl.owner == "" && idx.match(doc, b, &candidate) {
			found = append(found, candidate)
		}
	}
	return found
}

// importedMethods uses the declaration's local owner even for renamed or default exports.
func (idx *index) importedMethods(doc *document, b binding, name string) []symbol {
	owners := idx.imported(doc, b, b.member)
	matches := make([]symbol, 0, len(owners))
	for _, owner := range owners {
		local := owner.doc.words[owner.decl.word].name
		matches = append(matches, idx.methods(doc, name, local, b, true)...)
	}
	return matches
}

// methods narrows member candidates to a known receiver or retains ambiguous alternatives.
func (idx *index) methods(doc *document, name, hint string, b binding, known bool) []symbol {
	var matches, alternatives []symbol
	for _, candidate := range idx.candidates(name) {
		target := candidate.doc
		if b.module != "" {
			if !idx.match(doc, b, &candidate) {
				continue
			}
		} else if target != doc && (doc.lang != golang || doc.pkg != target.pkg ||
			filepath.Dir(doc.path) != filepath.Dir(target.path)) {
			continue
		}
		owner := candidate.decl.owner
		if owner == hint && target.words[candidate.decl.word].name == name {
			matches = append(matches, candidate)
		} else if hint != "" && owner != "" {
			alternatives = append(alternatives, candidate)
		}
	}
	if known || len(matches) > 0 {
		return matches
	}
	return alternatives
}

// candidates charges a whole candidate set so a partial lookup never picks an arbitrary winner.
func (idx *index) candidates(name string) []symbol {
	candidates := idx.byName[name]
	idx.remaining -= len(candidates)
	if idx.remaining < 0 {
		return nil
	}
	return candidates
}
