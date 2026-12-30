//go:build integration

package tests

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// rewriteReloadConfig changes one exact fragment of the test-owned YAML.
func rewriteReloadConfig(_ context.Context, h *runtimeCase, in struct {
	From           string `json:"from"`
	To             string `json:"to"`
	DefinitionFile string `json:"definition_file"`
},
) (any, error) {
	const definition = "${definition}"
	name := strings.TrimSuffix(in.DefinitionFile, ".md")
	in.From, in.To = strings.ReplaceAll(in.From, definition, name), strings.ReplaceAll(in.To, definition, name)
	return nil, h.daemon.RewriteConfig(in.From, in.To)
}

// writeReloadFile writes a file at a case-relative fixture path.
func writeReloadFile(_ context.Context, h *runtimeCase, in struct {
	Path    string `json:"path"`    // Case-relative path.
	Content string `json:"content"` // Text or byte pattern to write.
	Repeat  int    `json:"repeat"`  // Optional number of copies of the pattern.
},
) (any, error) {
	if in.Repeat != 0 {
		const maxFixtureBytes = 4 << 20
		if in.Repeat < 0 || in.Repeat > maxFixtureBytes || len(in.Content) > maxFixtureBytes/in.Repeat {
			return nil, errors.New("invalid repeated fixture size")
		}
		in.Content = strings.Repeat(in.Content, in.Repeat)
	}
	return nil, harness.WriteFile(h.dir, in.Path, in.Content)
}

// renameReloadPath moves an artifact between two case-relative fixture paths.
func renameReloadPath(_ context.Context, h *runtimeCase, in struct {
	From string `json:"from"`
	To   string `json:"to"`
},
) (any, error) {
	return nil, harness.RenamePath(h.dir, in.From, in.To)
}

// linkReloadDirectory creates a symlink between two case-relative fixture paths.
func linkReloadDirectory(_ context.Context, h *runtimeCase, in struct {
	Target string `json:"target"`
	Alias  string `json:"alias"`
},
) (any, error) {
	if err := harness.LinkDirectory(h.dir, in.Target, in.Alias); err != nil {
		return nil, err
	}
	return map[string]string{"cwd": filepath.Join(h.dir, in.Target), "alias": filepath.Join(h.dir, in.Alias)}, nil
}

// createCompletionFolders creates a bounded set of numbered directory entries in a test-owned folder.
func createCompletionFolders(ctx context.Context, h *runtimeCase, in struct {
	Path  string `json:"path"`  // Test-owned parent directory.
	Count int    `json:"count"` // Number of completion entries to create.
},
) (struct{}, error) {
	if err := requireFixturePath(h, in.Path); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, harness.CreateCompletionFolders(ctx, in.Path, in.Count)
}

// mutateReloadDefinitions simulates edits and a same-content replacement of two generated files.
func mutateReloadDefinitions(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	files, err := h.antigravity.MutateDefinitions()
	if err != nil {
		return nil, err
	}
	return map[string]any{"files": files}, nil
}

// readReloadFiles lists entries at a case-relative fixture path, optionally excluding known names.
func readReloadFiles(_ context.Context, h *runtimeCase, in struct {
	Path    string   `json:"path"`
	Exclude []string `json:"exclude"`
},
) (any, error) {
	names, err := harness.ReadFileNames(h.dir, in.Path, in.Exclude)
	if err != nil {
		return nil, err
	}
	return map[string]any{"files": names}, nil
}
