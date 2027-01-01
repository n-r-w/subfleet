package codenav

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf16"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/samber/mo"
	"m31labs.dev/canopy/pkg/facts"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// Work limits per parser invocation and nested syntax traversal.
const (
	maxParseMicros = 1_000_000
	maxDepth       = 256
)

// occurrence records one syntax identifier, not text in strings or comments.
type occurrence struct {
	loc       nav.Location // Half-open editor range.
	offset    uint32       // Byte position for lexical lookup.
	name      string       // Identifier spelling.
	qualifier string       // Expression preceding a field selection.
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
	exported string            // Public module name, empty for private bindings.
}

// document is immutable once published and contains no parser or tree pointers.
type document struct {
	root    string                   // Verified checkout base for module resolution.
	path    string                   // Admitted identity.
	lang    string                   // Grammar family.
	pkg     string                   // Go package name.
	imports map[string]binding       // Local name to imported symbol.
	words   []occurrence             // In source order, including declarations.
	defs    map[string][]declaration // Bindings by local spelling.
	partial bool                     // Syntax processing hit a work limit.
}

// at finds the identifier under the cursor in logical editor coordinates.
func (d *document) at(line, col int) *occurrence {
	for i, w := range d.words {
		if w.loc.Line == line && w.loc.Character <= col && col < w.loc.EndCharacter {
			return &d.words[i]
		}
	}
	return nil
}

// bind translates language facts into local aliases without retaining any syntax nodes.
func (d *document) bind(imports []facts.ImportRef) {
	for _, ref := range imports {
		if ref.Kind == factPackage {
			d.pkg = ref.Name
			continue
		}
		if ref.Kind == factMod {
			d.imports[ref.Name] = binding{
				module: ref.Name,
				member: "",
			}
			continue
		}
		switch ref.Kind {
		case factImport, factFromImport, factUse:
		default:
			continue
		}
		local, b := importedBinding(d.lang, ref)
		if local != "" && local != blankIdentifier {
			d.imports[local] = b
		}
	}
}

// explicitPaths requests only directly named files outside a verified workspace.
func (d *document) explicitPaths() []string {
	var paths []string
	for _, b := range d.imports {
		if strings.HasPrefix(b.module, ".") && language(b.module) != "" {
			paths = append(paths, filepath.Join(filepath.Dir(d.path), b.module))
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
		if decl.owner != "" {
			continue
		}
		scope, scoped := decl.scope.Get()
		if scoped {
			if offset < scope.start || offset >= scope.end {
				continue
			}
		} else if d.lang == golang && decl.hint == "" {
			continue
		}
		previous, hasScope := best.scope.Get()
		if !found || !hasScope || scoped && scope.start >= previous.start {
			best = decl
			found = true
		}
	}
	return best, found
}

// parse keeps parser resources local and releases the tree before publishing the summary.
func parse(ctx context.Context, root, path, text, lang string) (*document, error) {
	entry := grammars.DetectLanguageByName(lang)
	if entry == nil {
		return nil, fmt.Errorf("missing embedded grammar %q", lang)
	}
	grammar := entry.Language()
	parser := ts.NewParser(grammar)
	var canceled uint32
	parser.SetCancellationFlag(&canceled)
	stop := context.AfterFunc(ctx, func() { atomic.StoreUint32(&canceled, 1) })
	defer stop()
	parser.SetTimeoutMicros(maxParseMicros)
	src := []byte(text)
	var tree *ts.Tree
	var err error
	if entry.TokenSourceFactory != nil {
		tree, err = parser.ParseWithTokenSource(src, entry.TokenSourceFactory(src, grammar))
	} else {
		tree, err = parser.Parse(src)
	}
	if tree != nil {
		defer tree.Release()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	doc := &document{
		root:    root,
		path:    path,
		lang:    family(lang),
		pkg:     "",
		imports: make(map[string]binding),
		words:   nil,
		defs:    make(map[string][]declaration),
		partial: tree.ParseRuntime().Truncated,
	}
	doc.bind(facts.ExtractImports(tree))
	scan := scanner{
		exports:     make(map[string]string),
		doc:         doc,
		lang:        grammar,
		source:      src,
		definitions: make(map[uint32]bool),
		cursor:      0,
		column:      0,
	}
	for _, def := range facts.ExtractDefinitionSpans(tree) {
		scan.definitions[def.NameStartByte] = true
	}
	scan.walk(tree.RootNode(), 0)
	for local, public := range scan.exports {
		for i, decl := range doc.defs[local] {
			if decl.scope.IsNone() && decl.owner == "" {
				doc.defs[local][i].exported = public
			}
		}
	}
	return doc, ctx.Err()
}

// scanner supplements Canopy declarations with lexical and non-call identifier syntax.
type scanner struct {
	exports     map[string]string // Local names listed by a separate export statement.
	doc         *document         // Summary being built.
	lang        *ts.Language      // Grammar for field and node names.
	source      []byte            // Logical parser input.
	definitions map[uint32]bool   // Canopy declaration name positions.
	cursor      int               // End of last converted span in bytes.
	column      int               // Corresponding UTF-16 column.
}

// walk visits named nodes in source order without indexing import clauses as uses.
func (s *scanner) walk(n *ts.Node, depth int) {
	if n == nil {
		return
	}
	if depth > maxDepth || len(s.doc.words) >= maxNames {
		s.doc.partial = true
		return
	}
	switch n.Type(s.lang) {
	case nodeExportStatement:
		value := n.ChildByFieldName(fieldValue, s.lang)
		if value != nil && value.Type(s.lang) == nodeIdentifier && s.isDefaultExport(n) {
			s.exports[value.Text(s.source)] = nodeDefault
			return
		}
	case nodeExportSpecifier:
		local := s.field(n, fieldName)
		alias := s.field(n, fieldAlias)
		if alias == "" {
			alias = local
		}
		s.exports[local] = alias
		return
	case nodeImportStatement, nodeImportFromStatement, nodeImportDeclaration, nodePackageClause,
		nodeUseDeclaration:
		return
	case nodeIdentifier, nodeFieldIdentifier, nodeTypeIdentifier, nodePropertyIdentifier,
		nodeShorthandPropertyIdentifier, nodeShorthandPropertyIdentifierPattern:
		s.record(n)
		return
	}
	for i := range n.ChildCount() {
		if child := n.Child(i); child.IsNamed() {
			s.walk(child, depth+1)
		}
	}
}

// isDefaultExport distinguishes named and default exports for both clauses and declarations.
func (s *scanner) isDefaultExport(statement *ts.Node) bool {
	return statement.ChildCount() > 1 && statement.Child(1).Type(s.lang) == nodeDefault
}

// advance converts each byte only once, including on long single-line documents.
func (s *scanner) advance(end int) int {
	for _, r := range string(s.source[s.cursor:end]) {
		if r == '\n' {
			s.column = 0
		} else {
			s.column += utf16.RuneLen(r)
		}
	}
	s.cursor = end
	return s.column
}

// record separates the declaration site from identifier uses and qualified selections.
func (s *scanner) record(n *ts.Node) {
	if n.EndByte() <= n.StartByte() || n.Parent() == nil {
		return
	}
	if int(n.StartByte()) < s.cursor || int(n.EndByte()) > len(s.source) {
		return
	}
	name := n.Text(s.source)
	if name == blankIdentifier && s.doc.lang == golang {
		return
	}
	line := int(n.StartPoint().Row)
	start := s.advance(int(n.StartByte()))
	end := s.advance(int(n.EndByte()))
	loc := nav.Location{
		Path:         s.doc.path,
		Line:         line,
		Character:    start,
		EndLine:      line,
		EndCharacter: end,
	}
	parent := n.Parent()
	qualifier := ""
	switch parent.Type(s.lang) {
	case nodeSelectorExpression, nodeMemberExpression, nodeAttribute, nodeFieldExpression,
		nodeScopedIdentifier, nodeQualifiedType:
		if parent.NamedChildCount() > 1 && parent.NamedChild(0) != n {
			qualifier = s.qualifier(parent)
		}
	}
	wordIndex := len(s.doc.words)
	s.doc.words = append(s.doc.words, occurrence{
		loc:       loc,
		offset:    n.StartByte(),
		name:      name,
		qualifier: qualifier,
	})
	if qualifier != "" || !s.declares(n) {
		return
	}
	decl := s.binding(n, wordIndex)
	s.doc.defs[name] = append(s.doc.defs[name], decl)
}

// qualifier maps implicit method receivers to their enclosing class or implementation.
func (s *scanner) qualifier(parent *ts.Node) string {
	name := parent.NamedChild(0).Text(s.source)
	if name != nodeThis && name != nodeSelf {
		return name
	}
	for p := parent.Parent(); p != nil; p = p.Parent() {
		switch p.Type(s.lang) {
		case nodeClassDefinition, nodeClassDeclaration, nodeImplItem:
			return s.field(p, fieldName, fieldType)
		}
	}
	return name
}

// declares recognizes locals and parameters not covered by top-level facts.
func (s *scanner) declares(n *ts.Node) bool {
	p := n.Parent()
	kind := p.Type(s.lang)
	switch kind {
	case nodeExpressionList:
		outer := p.Parent()
		return outer != nil &&
			(outer.Type(s.lang) == nodeShortVarDeclaration || outer.Type(s.lang) == nodeRangeClause) && outer.NamedChild(0) == p
	case nodeParameters, nodeFormalParameters:
		return true
	case nodeParameterDeclaration, nodeVarSpec, nodeConstSpec, nodeFieldDeclaration:
		return n.Type(s.lang) != nodeTypeIdentifier && p.ChildByFieldName(fieldType, s.lang) != n
	case nodeAssignment, nodeLetDeclaration, nodeVariableDeclarator, nodeRequiredParameter,
		nodeOptionalParameter, nodeTypedParameter, nodeDefaultParameter, nodeParameter, nodeTypeSpec,
		nodePropertySignature, nodePublicFieldDefinition:
		return p.NamedChild(0) == n
	case nodeArrowFunction:
		return p.ChildByFieldName(nodeParameter, s.lang) == n
	case nodeFunctionDeclaration, nodeFunctionDefinition, nodeFunctionItem,
		nodeMethodDeclaration, nodeMethodDefinition, nodeClassDefinition, nodeClassDeclaration,
		nodeInterfaceDeclaration, nodeTypeAliasDeclaration, nodeStructItem, nodeEnumItem:
		return p.ChildByFieldName(fieldName, s.lang) == n
	}
	return s.definitions[n.StartByte()]
}

// binding walks outward from a name, keeping parameters inside the function but its name outside.
func (s *scanner) binding(n *ts.Node, wordIndex int) declaration {
	parent := n.Parent()
	d := declaration{
		word:     wordIndex,
		scope:    mo.None[region](),
		owner:    "",
		hint:     s.typeHint(parent),
		exported: "",
	}
	if s.doc.lang != javascript {
		d.exported = n.Text(s.source)
	}
	for p := parent; p != nil; p = p.Parent() {
		switch p.Type(s.lang) {
		case nodeExportStatement:
			d.exported = n.Text(s.source)
			if s.isDefaultExport(p) {
				d.exported = nodeDefault
			}
		case nodeFunctionDeclaration, nodeFunctionDefinition, nodeFunctionItem,
			nodeMethodDeclaration, nodeMethodDefinition, nodeArrowFunction, nodeFunctionExpression,
			nodeFuncLiteral, nodeLambda, nodeClosureExpression:
			if p == parent && p.ChildByFieldName(fieldName, s.lang) == n {
				if receiver := p.ChildByFieldName(
					fieldReceiver,
					s.lang,
				); receiver != nil &&
					receiver.NamedChildCount() > 0 {
					d.owner = s.typeHint(receiver.NamedChild(0))
				}
				continue
			}
			d.scope = mo.Some(region{
				start: p.StartByte(),
				end:   p.EndByte(),
			})
			return d
		case nodeBlock, nodeStatementBlock, nodeForStatement, nodeIfStatement:
			if s.doc.lang == python {
				continue
			}
			d.scope = mo.Some(s.visibility(parent, p))
			return d
		case nodeClassDefinition, nodeClassDeclaration, nodeTypeSpec, nodeInterfaceDeclaration,
			nodeStructItem, nodeImplItem:
			if p != parent {
				d.owner = s.field(p, fieldName, fieldType)
				return d
			}
		}
	}
	return d
}

// visibility excludes a Go or Rust initializer from its new variable's scope.
func (s *scanner) visibility(parent, block *ts.Node) region {
	start := block.StartByte()
	switch parent.Type(s.lang) {
	case nodeExpressionList:
		start = parent.Parent().EndByte()
	case nodeLetDeclaration, nodeVarSpec, nodeConstSpec:
		start = parent.EndByte()
	}
	return region{
		start: start,
		end:   block.EndByte(),
	}
}

// field returns the first matching grammar field.
func (s *scanner) field(n *ts.Node, names ...string) string {
	for _, name := range names {
		if child := n.ChildByFieldName(name, s.lang); child != nil {
			return child.Text(s.source)
		}
	}
	return ""
}

// typeHint handles explicit annotations and direct construction without evaluating expressions.
func (s *scanner) typeHint(n *ts.Node) string {
	if n.Type(s.lang) == nodeExpressionList && n.Parent() != nil {
		n = n.Parent()
	}
	if hint := s.field(n, fieldType); hint != "" {
		return strings.TrimLeft(hint, ": *&")
	}
	value := n.ChildByFieldName(fieldValue, s.lang)
	if value == nil {
		value = n.ChildByFieldName(fieldRight, s.lang)
	}
	for value != nil {
		switch value.Type(s.lang) {
		case nodeExpressionList, nodeUnaryExpression:
			if value.NamedChildCount() != 1 {
				return ""
			}
			value = value.NamedChild(0)
		case nodeNewExpression, nodeCompositeLiteral, nodeStructExpression, nodeCall:
			return s.field(value, fieldConstructor, fieldType, fieldName, fieldFunction)
		default:
			return ""
		}
	}
	return ""
}
