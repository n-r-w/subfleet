//go:build integration

package antigravity

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// MutateDefinitions edits one generated definition and replaces another with identical content.
func (h *Fixture) MutateDefinitions() ([]string, error) {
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
	return kept, nil
}
