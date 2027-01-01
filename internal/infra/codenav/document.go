package codenav

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/mo"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// occurrence records one syntax identifier, not text in strings or comments.
type occurrence struct {
	line       uint32 // Zero-based row of this single-line identifier.
	char       uint32 // Inclusive UTF-16 column.
	endChar    uint32 // Exclusive UTF-16 column.
	offset     uint32 // Byte position for lexical lookup.
	name       string // Identifier spelling.
	qualifier  string // Expression or type qualifying a field selection.
	literalKey bool   // Qualifier names the explicit composite type, not a variable.
}

// location expands a cached occurrence only when comparing or returning a target.
func (w occurrence) location(path string) nav.Location {
	return nav.Location{
		Path:         path,
		OpeningPath:  path,
		Line:         int(w.line),
		Character:    int(w.char),
		EndLine:      int(w.line),
		EndCharacter: int(w.endChar),
	}
}

// region is a half-open visibility interval in logical document bytes.
type region struct {
	start uint32 // First visible byte.
	end   uint32 // End of enclosing lexical construct.
}

// declaration associates a binding with its visibility interval and receiver information.
type declaration struct {
	word     int               // Index of the defining occurrence.
	scope    mo.Option[region] // Lexical region, absent for module bindings.
	owner    string            // Declaring receiver type for methods and fields.
	hint     string            // Explicit or constructed type of a variable.
	exported []string          // Explicit script exports, empty for private or non-script bindings.
	mapType  bool              // Direct Go map declaration, whose keys are ordinary expressions.
	excluded region            // Outer-scope input inside a comprehension.
}

// visibleAt excludes member names, shadowed initializers and out-of-scope uses.
func (decl declaration) visibleAt(offset uint32, lang string) bool {
	if decl.owner != "" {
		return false
	}
	scope, scoped := decl.scope.Get()
	if !scoped {
		return lang != golang || decl.hint != ""
	}
	return offset >= scope.start && offset < scope.end &&
		(offset < decl.excluded.start || offset >= decl.excluded.end)
}

// document is immutable once published and contains no parser or tree pointers.
type document struct {
	root    string                   // Verified checkout base for module resolution.
	path    string                   // Admitted identity.
	lang    string                   // Grammar family.
	pkg     string                   // Go package name.
	imports map[string][]binding     // Imports by local spelling and lexical region.
	words   []occurrence             // In source order, including declarations.
	defs    map[string][]declaration // Bindings by local spelling.
	partial bool                     // Syntax processing hit a work limit.
}

// at finds the identifier under the cursor in logical editor coordinates.
func (d *document) at(line, col int) *occurrence {
	for i, w := range d.words {
		if int(w.line) == line && int(w.char) <= col && col < int(w.endChar) {
			return &d.words[i]
		}
	}
	return nil
}

// importAt chooses the innermost visible alias, falling back to module imports.
func (d *document) importAt(name string, offset uint32) (binding, bool) {
	var best binding
	found := false
	for _, b := range d.imports[name] {
		if b.scope.end != 0 && (offset < b.scope.start || offset >= b.scope.end) {
			continue
		}
		if !found || b.scope.start >= best.scope.start {
			best, found = b, true
		}
	}
	return best, found
}

// explicitPaths requests only direct import candidates, including outside a verified workspace.
func (d *document) explicitPaths() []string {
	var paths []string
	seen := make(map[string]bool)
	for _, bindings := range d.imports {
		for _, b := range bindings {
			if !strings.HasPrefix(b.module, ".") {
				continue
			}
			if d.lang == python {
				paths = append(paths, b.pythonPaths(d)...)
				continue
			}
			if seen[b.module] {
				continue
			}
			seen[b.module] = true
			if language(b.module) != "" {
				paths = append(paths, filepath.Join(filepath.Dir(d.path), b.module))
			} else if d.lang == javascript {
				for _, base := range b.scriptBases(d) {
					for ext := range scriptGrammars() {
						paths = append(paths, base+ext)
					}
				}
			}
		}
	}
	slices.Sort(paths)
	return paths
}

// local selects the innermost visible declaration and handles a cursor on a definition itself.
func (d *document) local(name string, offset uint32) (declaration, bool) {
	var best declaration
	found := false
	for _, decl := range d.defs[name] {
		start := d.words[decl.word].offset
		if start == offset {
			return decl, true
		}
		if !decl.visibleAt(offset, d.lang) {
			continue
		}
		scope, scoped := decl.scope.Get()
		previous, hasScope := best.scope.Get()
		if !found || !hasScope || scoped && scope.start >= previous.start {
			best = decl
			found = true
		}
	}
	// A function-local Python import shadows declarations in enclosing scopes.
	if found && d.lang == python {
		if b, ok := d.importAt(name, offset); ok && b.scope.start > best.scope.OrEmpty().start {
			return declaration{}, false
		}
	}
	return best, found
}
