package codenav

import (
	"path/filepath"
	"slices"
	"strings"

	"m31labs.dev/canopy/pkg/facts"
)

// binding describes a direct module or member import, including its local alias.
type binding struct {
	module string // Import path, relative or package-qualified.
	scope  region // Python function body; zero for file-wide imports.
	member string // Exported name; empty for a namespace.
}

// importedBinding normalizes the source and local names of a language import.
func importedBinding(lang string, ref facts.ImportRef) (string, binding) {
	b := binding{
		scope:  region{},
		module: ref.Path,
		member: "",
	}
	local := ref.Name
	switch lang {
	case golang:
		local = filepath.Base(ref.Path)
	case javascript:
		if !strings.HasPrefix(ref.Path, ".") {
			return "", binding{}
		}
		if ref.Name != namespaceImport {
			b.member = ref.Name
		}
	case python:
		if ref.Kind == factFromImport {
			b.module = ref.From
			b.member = ref.Name
		} else {
			local = ref.Path
		}
		b.module = strings.ReplaceAll(strings.TrimLeft(b.module, "."), ".", "/")
		if ref.Relative > 0 {
			b.module = "./" + strings.Repeat("../", ref.Relative-1) + b.module
		}
	case rust:
		b.module = strings.ReplaceAll(ref.From, rustSeparator, "/")
		b.member = ref.Name
	}
	if ref.Alias != "" {
		local = ref.Alias
	}

	return local, b
}

// childModule interprets an imported member as a direct submodule.
func (b binding) childModule() binding {
	b.module = strings.TrimSuffix(b.module, "/") + "/" + b.member
	b.member = ""
	return b
}

// pythonPaths lists explicit relative sources and possible child modules.
func (b binding) pythonPaths(d *document) []string {
	var paths []string
	base := filepath.Join(filepath.Dir(d.path), b.module)
	paths = append(paths, filepath.Join(base, pythonEntry))
	if !strings.HasSuffix(b.module, "/") {
		paths = append(paths, base+pythonExtension)
	}
	if b.member != "" && b.member != namespaceImport {
		child := filepath.Join(filepath.Dir(d.path), b.childModule().module)
		paths = append(paths, child+pythonExtension, filepath.Join(child, pythonEntry))
	}
	return paths
}

// scriptBases lists possible stems for a direct JS-family module or its directory entry.
func (b binding) scriptBases(from *document) []string {
	base := filepath.Join(filepath.Dir(from.path), b.module)
	return []string{base, filepath.Join(base, javascriptIndex)}
}

// matches compares an import with an admitted file, never probing the filesystem.
func (b binding) matches(from, to *document) bool {
	module := filepath.FromSlash(b.module)
	dir := filepath.Dir(from.path)
	switch from.lang {
	case golang:
		target, err := filepath.Rel(from.root, filepath.Dir(to.path))
		if err != nil {
			return false
		}
		if target == "." {
			return filepath.Base(module) == to.pkg
		}
		return strings.HasSuffix("/"+b.module, "/"+filepath.ToSlash(target))
	case javascript:
		if language(module) != "" {
			return to.path == filepath.Join(dir, module)
		}
		stem := strings.TrimSuffix(to.path, filepath.Ext(to.path))
		return slices.Contains(b.scriptBases(from), stem)
	case python:
		if strings.HasPrefix(module, ".") {
			return moduleFile(to.path, filepath.Join(dir, module), pythonExtension, pythonEntry)
		}
		return moduleFile(to.path, filepath.Join(dir, module), pythonExtension, pythonEntry) ||
			moduleFile(to.path, filepath.Join(from.root, module), pythonExtension, pythonEntry)
	case rust:
		module = strings.TrimPrefix(module, cratePrefix)
		module = strings.TrimPrefix(module, selfPrefix)
		return moduleFile(to.path, filepath.Join(dir, module), rustExtension, rustEntry) ||
			moduleFile(to.path, filepath.Join(from.root, rustSource, module), rustExtension, rustEntry)
	}
	return false
}

// moduleFile accepts either a module source or its package entry point.
func moduleFile(path, module, ext, entry string) bool {
	return path == module+ext || path == filepath.Join(module, entry)
}
