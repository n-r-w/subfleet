package webmonitor

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/samber/mo"

	web "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// GetTaskActivityDetail projects the current logical tool at any visible observation cursor.
func (s *Service) GetTaskActivityDetail(ctx context.Context, id string, cursor int64) (web.TaskActivityDetail, error) {
	var page ActivityPage
	err := s.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		var found bool
		var readErr error
		page, found, readErr = read.ReadTaskActivityDetail(ctx, id, cursor)
		if readErr == nil && !found {
			return fmt.Errorf("%w: %q", web.ErrUnknownTask, id)
		}
		return readErr
	})
	if err != nil {
		return web.TaskActivityDetail{}, err
	}
	rows, _ := projectTaskPage(page)
	var folded transcript.ManagedTool
	var addressed bool
	var cwd string
	for i := range rows {
		row := &rows[i]
		if row.Cursor == cursor {
			addressed = !row.Hidden
		}
		if folded.Cursor == 0 {
			cwd = page.Rows[i].ManagedCWD
		}
		folded = mergeTaskTool(&folded, row)
	}
	if !addressed {
		return web.TaskActivityDetail{}, fmt.Errorf("%w: %q", web.ErrUnknownTask, id)
	}
	// Build the label from raw arguments before preparing display values and grants.
	preview := transcript.BuildToolPreview(
		folded.Item.ToolSubject,
		transcript.FormatToolArguments(folded.Item.ToolArgs),
		folded.Item.Text,
		toolPreviewMaxRunes,
	)
	// Prepare the folded payload using the invocation's working directory for grants.
	row := taskActivity(&page.Rows[0])
	row.Kind, row.Chat = folded.Kind, mo.Some(folded.Item)
	s.prepareTaskActivityDisplay(id, cwd, &row)
	return web.TaskActivityDetail{
		ResolvedCursor: folded.Cursor,
		Kind:           folded.Kind,
		CompletedAt:    folded.CompletedAt,
		ToolSubject:    folded.Item.ToolSubject,
		ToolPreview:    preview,
		ToolArgs:       row.Chat.OrEmpty().ToolArgs,
		ToolArgLinks:   row.ToolArgLinks,
		Text:           folded.Item.Text,
		Error:          folded.Item.Diagnostic,
		ToolFailed:     folded.Item.ToolFailed,
		ToolBackground: folded.Item.ToolBackground,
		NestedTools:    folded.Item.NestedTools,
	}, nil
}

// GetSessionEntryDetail replays the merged interval and selects the exact visible native tool slot.
func (s *Service) GetSessionEntryDetail(
	ctx context.Context, id string, cursor int64, slot int,
) (web.SessionEntryDetail, error) {
	var entry transcript.Entry
	var cwd string
	err := s.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		window, found, readErr := read.ReadSessionWindow(ctx, id)
		if readErr != nil {
			return readErr
		}
		if !found {
			return fmt.Errorf("%w: %q", web.ErrUnknownSession, id)
		}
		cwd = window.Record.PhysicalCWD
		entry, readErr = findSessionTool(ctx, read, id, cursor, slot, &window)
		return readErr
	})
	if err != nil {
		return web.SessionEntryDetail{}, err
	}
	mapped := s.mapTranscriptEntry(&entry, id, cwd)
	detail := mapped.Detail
	input := transcript.BuildToolPreview(entry.Subject, entry.ToolArgs, "", math.MaxInt)
	if detail == mapped.Result || strings.TrimSpace(detail) == input {
		detail = ""
	}
	return web.SessionEntryDetail{
		ToolState:      mapped.ToolState,
		CompletedAt:    mapped.CompletedAt,
		Subject:        mapped.Subject,
		ToolPreview:    transcriptToolPreview(&entry),
		ToolArgs:       mapped.ToolArgs,
		Result:         mapped.Result,
		Detail:         detail,
		ToolBackground: mapped.ToolBackground,
		NestedTools:    mapped.NestedTools,
	}, nil
}

// findSessionTool resolves the exact slot using the same merged replay as session history.
func findSessionTool(
	ctx context.Context, read SessionReadSnapshot, id string, cursor int64, slot int, window *SessionWindow,
) (transcript.Entry, error) {
	for _, interval := range buildReplayIntervals(window.Prompts, window.Points) {
		if interval.cursor.Last < cursor {
			continue
		}
		if interval.cursor.First > cursor {
			break
		}
		rows, err := replaySessionInterval(ctx, read, id, &interval)
		if err != nil {
			return transcript.Entry{}, err
		}
		for i := range rows {
			row := &rows[i]
			if row.activity.Cursor == cursor && row.activity.Slot == slot {
				if entry, ok := row.entry.Get(); ok && entry.Kind == transcript.Tool && !entry.Hidden {
					return entry, nil
				}
			}
		}
	}
	return transcript.Entry{}, web.ErrAnchorNotFound
}
