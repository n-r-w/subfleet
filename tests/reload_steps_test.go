//go:build integration

package tests

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
)

// rewriteReloadConfig changes one exact fragment of the test-owned YAML.
func rewriteReloadConfig(_ context.Context, h *runtimeCase, in struct {
	From           string `json:"from"`
	To             string `json:"to"`
	DefinitionFile string `json:"definition_file"`
},
) (any, error) {
	data, err := os.ReadFile(filepath.Join(h.dir, "subfleet.yaml"))
	if err != nil {
		return nil, err
	}
	const definition = "${definition}"
	name := strings.TrimSuffix(in.DefinitionFile, ".md")
	in.From, in.To = strings.ReplaceAll(in.From, definition, name), strings.ReplaceAll(in.To, definition, name)
	cfg := string(data)
	if in.From == "" || strings.Count(cfg, in.From) != 1 {
		return nil, fmt.Errorf("reload fixture config must contain exactly one %q", in.From)
	}
	return nil, harness.WriteConfig(h.dir, strings.Replace(cfg, in.From, in.To, 1))
}

// writeReloadFile writes a file at a case-relative fixture path.
func writeReloadFile(_ context.Context, h *runtimeCase, in struct {
	Path    string `json:"path"`
	Content string `json:"content"`
},
) (any, error) {
	if !filepath.IsLocal(in.Path) {
		return nil, fmt.Errorf("invalid reload fixture path %q", in.Path)
	}
	return nil, os.WriteFile(filepath.Join(h.dir, in.Path), []byte(in.Content), 0o600)
}

// renameReloadPath moves an artifact between two case-relative fixture paths.
func renameReloadPath(_ context.Context, h *runtimeCase, in struct {
	From string `json:"from"`
	To   string `json:"to"`
},
) (any, error) {
	if !filepath.IsLocal(in.From) || !filepath.IsLocal(in.To) {
		return nil, fmt.Errorf("invalid reload fixture paths %q and %q", in.From, in.To)
	}
	return nil, os.Rename(filepath.Join(h.dir, in.From), filepath.Join(h.dir, in.To))
}

// linkReloadDirectory creates a symlink between two case-relative fixture paths.
func linkReloadDirectory(_ context.Context, h *runtimeCase, in struct {
	Target string `json:"target"`
	Alias  string `json:"alias"`
},
) (any, error) {
	if !filepath.IsLocal(in.Target) || !filepath.IsLocal(in.Alias) {
		return nil, fmt.Errorf("invalid reload fixture alias %q -> %q", in.Alias, in.Target)
	}
	target := filepath.Join(h.dir, in.Target)
	if err := os.MkdirAll(target, 0o700); err != nil {
		return nil, err
	}
	return nil, os.Symlink(target, filepath.Join(h.dir, in.Alias))
}

// mutateReloadDefinitions simulates edits and a same-content replacement of two generated files.
func mutateReloadDefinitions(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	dir := filepath.Join(h.dir, "definitions")
	const decoy = "subfleet-manual-deadbeef.md"
	kept := []string{decoy}
	for _, role := range []string{"edited", "replaced"} {
		matches, err := filepath.Glob(filepath.Join(dir, "subfleet-"+role+"-*.md"))
		if err != nil {
			return nil, err
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("expected one installed definition for %q, got %v", role, matches)
		}
		path := matches[0]
		kept = append(kept, filepath.Base(path))
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if role == "edited" {
			// Preserve size and time so only a byte comparison can detect this in-place edit.
			data[0] = '#'
			if err := os.WriteFile(path, data, 0o600); err != nil {
				return nil, err
			}
			if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				return nil, err
			}
			continue
		}
		replacement := filepath.Join(dir, "replacement")
		if err := os.WriteFile(replacement, data, 0o600); err != nil {
			return nil, err
		}
		if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
			return nil, err
		}
		if err := os.Rename(replacement, path); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, decoy), []byte("user document"), 0o600); err != nil {
		return nil, err
	}
	slices.Sort(kept)
	return map[string]any{"files": kept}, nil
}

// readReloadFiles lists entries at a case-relative fixture path, optionally excluding known names.
func readReloadFiles(_ context.Context, h *runtimeCase, in struct {
	Path    string   `json:"path"`
	Exclude []string `json:"exclude"`
},
) (any, error) {
	if !filepath.IsLocal(in.Path) {
		return nil, fmt.Errorf("invalid reload fixture path %q", in.Path)
	}
	entries, err := os.ReadDir(filepath.Join(h.dir, in.Path))
	if err != nil {
		return nil, err
	}
	names := make([]any, 0, len(entries))
	for _, entry := range entries {
		if !slices.Contains(in.Exclude, entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return map[string]any{"files": names}, nil
}
