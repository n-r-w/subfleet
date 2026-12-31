package webmonitor

import (
	"context"
	"io"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

//go:generate go tool mockgen -source=monitor_feed.go -destination=monitor_feed_mock_test.go -package=webmonitor -build_constraint=!integration

// MonitorFeedFactory attaches a cursor-free workspace feed to an admitted web stream.
type MonitorFeedFactory interface {
	// OpenFeed returns a connection with monitor_ready available for delivery.
	OpenFeed(context.Context) (MonitorFeed, error)
}

// MonitorFeed provides nonblocking drain and notification to the stream reader.
type MonitorFeed interface {
	// Wake signals available events or closure.
	Wake() <-chan struct{}
	// TryNext consumes one queued event without blocking on native or repository work.
	TryNext() (web.StreamEvent, bool)
	// Close releases the connection's demand immediately.
	Close()
}

// monitorStream serves a workspace-only feed without attaching fleet or history subscriptions.
type monitorStream struct {
	feed MonitorFeed
}

var _ web.TranscriptStream = (*monitorStream)(nil)

// Close releases the workspace-only stream's live demand.
func (s *monitorStream) Close() { s.feed.Close() }

// ReadNext waits for workspace events or stream shutdown.
func (s *monitorStream) ReadNext(ctx context.Context) (web.StreamEvent, error) {
	for {
		if err := ctx.Err(); err != nil {
			return web.StreamEvent{}, err
		}
		if event, ready := s.feed.TryNext(); ready {
			return event, nil
		}
		select {
		case <-ctx.Done():
			return web.StreamEvent{}, ctx.Err()
		case _, open := <-s.feed.Wake():
			if !open {
				return web.StreamEvent{}, io.EOF
			}
		}
	}
}
