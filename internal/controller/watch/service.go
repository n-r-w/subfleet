// Package watch observes the local Operator API in an interactive terminal.
package watch

import (
	"context"
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

// Run observes the current project's daemon sessions until the terminal or process requests exit.
func Run(
	ctx context.Context,
	resolveScope func(context.Context, string) (string, mo.Option[string], error),
	endpoint, agent string,
	colors *theme.Theme, input, output *os.File,
) error {
	if !term.IsTerminal(input.Fd()) || !term.IsTerminal(output.Fd()) {
		return errors.New("watch requires an interactive terminal")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get watch directory: %w", err)
	}
	physical, gitCommonDir, err := resolveScope(ctx, cwd)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	operatorClient, err := transport.New(endpoint, agent, physical, gitCommonDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	program := tea.NewProgram(newModel(ctx, operatorClient, physical, colors),
		tea.WithInput(input), tea.WithOutput(output), tea.WithoutSignalHandler())
	// Send waits for the event loop during startup. Canceling Tea's context instead would report a killed program.
	stop := context.AfterFunc(ctx, func() { program.Send(tea.Quit()) })
	defer stop()
	_, err = program.Run()
	return err
}
