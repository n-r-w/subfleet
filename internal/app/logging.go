package app

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/infra/logging"
)

// ConfigureLogging installs process diagnostics for one foreground daemon run.
func ConfigureLogging(cfg config.Config, foreground io.Writer) (*slog.LevelVar, func() error, error) {
	level := new(slog.LevelVar)
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return nil, nil, fmt.Errorf("configure daemon log level: %w", err)
	}
	writer, err := logging.New(cfg.StateDir, cfg.LogMaxSizeMiB, cfg.LogMaxArchives)
	if err != nil {
		return nil, nil, err
	}
	options := &slog.HandlerOptions{
		AddSource:   false,
		Level:       level,
		ReplaceAttr: maskLogBearers,
	}
	previous := slog.Default()
	slog.SetDefault(
		slog.New(
			slog.NewMultiHandler(
				slog.NewJSONHandler(writer, options),
				logging.NewForegroundHandler(foreground, options),
			),
		),
	)
	return level, func() error {
		slog.SetDefault(previous)
		return writer.Close()
	}, nil
}

// maskLogBearers protects both sinks when lifecycle logs or backend errors echo task metadata.
func maskLogBearers(_ []string, attr slog.Attr) slog.Attr {
	switch value := attr.Value.Any().(type) {
	case string:
		attr.Value = slog.StringValue(session.MaskBearers(value))
	case error:
		attr.Value = slog.StringValue(session.MaskBearers(value.Error()))
	}
	return attr
}
