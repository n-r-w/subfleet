package codenav

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
)

// Bound picker output and the context around each reference in UTF-16 columns.
const (
	maxLocations  = 500
	previewRadius = 80
	contextLines  = 2
)

// NavigateCode verifies the clean revision or overlays the editor's logical draft.
func (s *Service) NavigateCode(ctx context.Context, cmd web.CodeNavigationCommand) (web.CodeNavigationResult, error) {
	source, err := s.access.OpenNavigation(
		ctx,
		Selection{
			Token:        cmd.Token,
			TaskID:       cmd.Target.TaskID,
			SessionID:    cmd.Target.SessionID,
			ProjectKey:   cmd.Target.ProjectKey,
			WorktreeID:   cmd.Target.WorktreeID,
			WorktreePath: cmd.Target.WorktreePath,
			Root:         cmd.Root,
			Path:         cmd.Path,
		},
	)
	if err != nil {
		return web.CodeNavigationResult{}, fmt.Errorf("open navigation source: %w", err)
	}
	text, dirty := cmd.Content.Get()
	if !dirty {
		// Inspection hashes the exact disk bytes, including BOM and line endings.
		current := filerevision.Hash([]byte(source.Raw))
		if current != cmd.ExpectedHash.OrEmpty() {
			return web.CodeNavigationResult{}, &web.FileConflictError{
				CurrentHash: current,
				Message:     "source changed before navigation",
			}
		}
		text = LogicalText(source.Raw)
	}
	query := Query{
		Root:       source.Root,
		Path:       source.Path,
		Text:       text,
		Line:       cmd.Line,
		Character:  cmd.Character,
		References: cmd.References,
		Files:      source.Files,
	}
	result, err := s.engine.Navigate(ctx, query)
	if err != nil {
		return web.CodeNavigationResult{}, fmt.Errorf("resolve symbol: %w", err)
	}
	return projectLocations(ctx, source.Files, query, result)
}

// projectLocations issues one grant per file in the engine's ordered, unique results.
func projectLocations(ctx context.Context, files Workspace, q Query, result Result) (web.CodeNavigationResult, error) {
	out := web.CodeNavigationResult{
		Unavailable: result.Unavailable,
		Truncated:   result.Truncated,
		Locations:   nil,
	}
	remaining := result.Locations
	for len(remaining) > 0 {
		if err := ctx.Err(); err != nil {
			return web.CodeNavigationResult{}, err
		}
		if out.Truncated && len(out.Locations) == maxLocations {
			break
		}
		path, opening := remaining[0].Path, remaining[0].OpeningPath
		n := 1
		for n < len(remaining) && remaining[n].Path == path && remaining[n].OpeningPath == opening {
			n++
		}
		group := remaining[:n]
		remaining = remaining[n:]
		// A candidate may have become inaccessible since analysis. Never emit its path or snippet.
		target, err := files.Grant(ctx, opening, path)
		if err != nil {
			continue
		}
		// Only an admitted group can establish that an extra result exists.
		room := maxLocations - len(out.Locations)
		if len(group) > room {
			out.Truncated = true
			group = group[:room]
		}
		same := path == q.Path
		var lines []string
		if q.References {
			text := target.Text
			if same {
				text = q.Text
			}
			lines = strings.Split(text, "\n")
		}
		for _, hit := range group {
			loc := web.CodeNavigationLocation{
				Token:        target.Token,
				DisplayPath:  target.DisplayPath,
				ReadOnly:     target.ReadOnly,
				Path:         path,
				SameFile:     same,
				Line:         hit.Line,
				Character:    hit.Character,
				EndLine:      hit.EndLine,
				EndCharacter: hit.EndCharacter,
				Preview:      mo.None[string](),
				PreviewStart: 0,
				Before:       nil,
				After:        nil,
			}
			if hit.Line < len(lines) {
				loc.Preview, loc.PreviewStart = referencePreview(lines[hit.Line], hit.Character)
				loc.Before = referenceContext(lines[max(0, hit.Line-contextLines):hit.Line])
				loc.After = referenceContext(lines[hit.Line+1 : min(len(lines), hit.Line+1+contextLines)])
			}
			out.Locations = append(out.Locations, loc)
		}
	}
	if err := ctx.Err(); err != nil {
		return web.CodeNavigationResult{}, err
	}
	return out, nil
}

// referenceContext bounds adjacent lines even for generated or minified files.
func referenceContext(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		preview, _ := referencePreview(line, previewRadius)
		text := preview.OrEmpty()
		if len(text) < len(line) {
			text += "…"
		}
		result = append(result, text)
	}
	return result
}

// referencePreview keeps rune boundaries intact while measuring editor columns in UTF-16.
func referencePreview(line string, column int) (preview mo.Option[string], columnStart int) {
	start, offset, pos := 0, 0, 0
	for i, r := range line {
		if pos <= column-previewRadius {
			start, offset = i, pos
		}
		if pos >= column+previewRadius {
			return mo.Some(line[start:i]), offset
		}
		pos += utf16.RuneLen(r)
	}
	return mo.Some(line[start:]), offset
}
