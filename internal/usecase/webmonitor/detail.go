package webmonitor

import (
	"context"

	web "github.com/n-r-w/subfleet/internal/controller/web"
)

// GetTaskActivityDetail reports an item miss until logical tool reads are available.
func (s *Service) GetTaskActivityDetail(_ context.Context, _ string, _ int64) (web.TaskActivityDetail, error) {
	return web.TaskActivityDetail{}, web.ErrUnknownTask
}

// GetSessionEntryDetail reports an item miss until logical tool reads are available.
func (s *Service) GetSessionEntryDetail(_ context.Context, _ string, _ int64, _ int) (web.SessionEntryDetail, error) {
	return web.SessionEntryDetail{}, web.ErrUnknownSession
}
