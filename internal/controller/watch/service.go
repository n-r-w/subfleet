package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

const (
	// listThemesFlag identifies the CLI flag printed in invalid-theme guidance.
	listThemesFlag = "list-themes"

	// invalidThemeFormat formats configuration theme selection errors with discovery guidance.
	invalidThemeFormat = "configuration %q: %w; run sfw --%s to list available themes"
)

// ThemePreference holds raw theme selection inputs loaded from configuration.
type ThemePreference struct {
	// Theme holds the optional configured theme name.
	Theme mo.Option[string]
	// ConfigPath identifies the configuration file shown in invalid-theme errors.
	ConfigPath string
}

// ListThemes writes all available watch theme names to out, one per line.
func ListThemes(out io.Writer) error {
	_, err := fmt.Fprintln(out, strings.Join(theme.Names(), "\n"))
	return err
}

// Service runs the interactive watch terminal UI backed by a watch use case.
type Service struct {
	usecase Usecase
}

// New constructs a watch controller backed by usecase.
func New(usecase Usecase) *Service {
	return &Service{usecase: usecase}
}

// Run resolves the configured theme and observes the current project's daemon sessions until exit.
func (s *Service) Run(ctx context.Context, pref ThemePreference, input, output *os.File) error {
	colors, err := theme.Select(pref.Theme.OrElse(theme.Default))
	if err != nil {
		return fmt.Errorf(invalidThemeFormat, pref.ConfigPath, err, listThemesFlag)
	}
	if !term.IsTerminal(input.Fd()) || !term.IsTerminal(output.Fd()) {
		return errors.New("watch requires an interactive terminal")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get watch directory: %w", err)
	}
	session, err := s.usecase.Open(ctx, cwd)
	if err != nil {
		if errors.Is(err, ErrStartupCanceled) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	program := tea.NewProgram(
		newModel(ctx, session, colors),
		tea.WithInput(input),
		tea.WithOutput(output),
		tea.WithoutSignalHandler(),
	)
	// Send waits for the event loop during startup. Canceling Tea's context instead would report a killed program.
	stop := context.AfterFunc(ctx, func() { program.Send(tea.Quit()) })
	defer stop()
	_, err = program.Run()
	return err
}
