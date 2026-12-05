package app

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/infra/logging"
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
	//nolint:exhaustruct_v5 // The standard handlers otherwise keep their default formatting.
	options := &slog.HandlerOptions{Level: level}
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
