//go:build integration

package tests

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
	"github.com/n-r-w/subfleet-go/tests/internal/watch"
)

// screenRequest selects a private config and entry point for the current-frame case.
type screenRequest struct {
	CWD    string `json:"cwd"`
	Caller string `json:"caller"`
	Config string `json:"config"`
	SFW    bool   `json:"sfw"`
}

// openWatchScreen launches the CLI in a test-owned tmux PTY, separate from any backend terminal.
func openWatchScreen(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, screenRequest) (any, error) {
	return func(ctx context.Context, h *runtimeCase, in screenRequest) (any, error) {
		bin, err := exec.LookPath("tmux")
		if errors.Is(err, exec.ErrNotFound) {
			h.t.Skip("current-frame verification requires tmux on PATH")
		}
		if err != nil {
			return nil, err
		}
		if h.screen.Active() || h.daemon.Endpoint() == "" {
			return nil, errors.New("watch screen requires one active private daemon and no previous screen")
		}
		client, err := binary()
		if err != nil {
			return nil, err
		}
		path := h.daemon.ConfigPath()
		if in.Config != "" {
			if !filepath.IsLocal(in.Config) {
				return nil, fmt.Errorf("watch config must be case-relative: %q", in.Config)
			}
			path = filepath.Join(h.dir, in.Config)
		}
		if in.SFW {
			client.Path, err = harness.InstallWatchLauncher(h.t.TempDir(), client.Path)
			if err != nil {
				return nil, err
			}
		}
		return struct{}{}, h.screen.Open(ctx, bin, client, h.daemon.Endpoint(), in.CWD, in.Caller, path, in.SFW)
	}
}

// checkWatchScreen verifies properties of one current frame rather than the accumulated PTY bytes.
func checkWatchScreen(ctx context.Context, h *runtimeCase, in struct {
	Contains      []string           `json:"contains"`
	Absent        []string           `json:"absent"`
	Layout        string             `json:"layout"`
	Heading       string             `json:"heading"`
	Description   string             `json:"description"`
	Anchor        string             `json:"anchor"`
	BelowMoreThan int                `json:"below_more_than"`
	Divider       string             `json:"divider"`
	FirstHistory  string             `json:"first_history"`
	Foreground    map[string]string  `json:"foreground"`
	Background    map[string]string  `json:"background"`
	CardContrast  map[string]float64 `json:"card_contrast"`
},
) (any, error) {
	styled, err := h.screen.Capture(ctx)
	if err != nil {
		return nil, err
	}
	frame := watch.Frame(ansi.Strip(styled))
	for _, want := range in.Contains {
		if !strings.Contains(string(frame), want) {
			return nil, fmt.Errorf("watch frame does not contain %q:\n%s", want, frame)
		}
	}
	for _, unwanted := range in.Absent {
		if strings.Contains(string(frame), unwanted) {
			return nil, fmt.Errorf("watch frame contains unwanted %q:\n%s", unwanted, frame)
		}
	}
	if in.Layout != "" {
		if err := checkPaneLayout(frame, in.Layout); err != nil {
			return nil, err
		}
	}
	if in.Heading != "" {
		if err := checkWatchHeading(frame, in.Heading, in.Description); err != nil {
			return nil, err
		}
	}
	if in.Divider != "" {
		if err := checkWatchDivider(frame, styled, in.Divider, in.FirstHistory); err != nil {
			return nil, err
		}
	}
	if err := checkWatchColors(styled, in.Foreground, in.Background); err != nil {
		return nil, err
	}
	if len(in.CardContrast) != 0 {
		if err := checkWatchCardContrast(styled, string(frame), in.CardContrast); err != nil {
			return nil, err
		}
	}
	if in.Anchor != "" {
		return watchScreenAnchor(frame, in.Anchor, in.BelowMoreThan)
	}
	return struct{}{}, nil
}

// checkWatchDivider checks the viewport boundary and optionally the foreground of the divider cells.
func checkWatchDivider(frame watch.Frame, styled, want, firstHistory string) error {
	const shown, omitted, ruleStart, ruleCell = "shown", "omitted", "──", "─"
	row, first, next := frame.HistoryStart()
	rule := strings.HasPrefix(first, ruleStart) && strings.Trim(first, ruleCell) == ""
	if want == omitted && !rule && first != "" {
		return nil
	}
	if want == omitted || !rule || (firstHistory != "" && next != firstHistory) {
		return fmt.Errorf("watch divider %s below task: first=%q next=%q:\n%s", want, first, next, frame)
	}
	if want != shown {
		return checkWatchColors(strings.Split(styled, "\n")[row], map[string]string{ruleStart: want}, nil)
	}
	return nil
}

// checkWatchColors allows either the theme's true color or its terminal approximation.
func checkWatchColors(styled string, foreground, background map[string]string) error {
	for marker, want := range foreground {
		got := watch.ColorsAt(styled, marker).Foreground
		if !matchesWatchColor(got, want) {
			return fmt.Errorf("watch foreground at %q: got %s, want %s", marker, got, want)
		}
	}
	for marker, want := range background {
		got := watch.ColorsAt(styled, marker).Background
		if !matchesWatchColor(got, want) {
			return fmt.Errorf("watch background at %q: got %s, want %s", marker, got, want)
		}
	}
	return nil
}

// checkWatchCardContrast checks the same visible content separately on the prompt and answer surfaces.
func checkWatchCardContrast(styled, plain string, minimum map[string]float64) error {
	const prompt, answer = "▸  Prompt", "●  Assistant"
	promptStart, answerStart := strings.Index(plain, prompt), strings.Index(plain, answer)
	if promptStart < 0 || answerStart <= promptStart {
		return fmt.Errorf("watch prompt and answer not visible in order:\n%s", plain)
	}
	var failed []error
	for _, card := range []struct {
		label      string
		start, end int
	}{
		{label: prompt, start: promptStart, end: answerStart},
		{label: answer, start: answerStart, end: len(plain)},
	} {
		for marker, want := range minimum {
			offset := strings.Index(plain[card.start:card.end], marker)
			if offset < 0 {
				return fmt.Errorf("watch %s does not contain %q:\n%s", card.label, marker, plain)
			}
			if got, colors := watch.ContrastAt(styled, card.start+offset); got < want {
				failed = append(failed, fmt.Errorf("watch %s at %q: contrast %.2f of %s on %s, want at least %.2f",
					card.label, marker, got, colors.Foreground, colors.Background, want))
			}
		}
	}
	return errors.Join(failed...)
}

// matchesWatchColor compares a terminal slot or a true color and its 256-color approximation.
func matchesWatchColor(got, want string) bool {
	if got == want {
		return true
	}
	c := ansi.XParseColor(want)
	return c != nil && got == fmt.Sprintf("ansi:%d", ansi.Convert256(c))
}

// checkWatchHeading verifies the heading and separate description in the rightmost pane.
func checkWatchHeading(frame watch.Frame, heading, description string) error {
	gotHeading, gotDescription, ok := frame.Heading()
	if ok && gotHeading == heading && gotDescription == description {
		return nil
	}
	return fmt.Errorf(
		"watch heading %q with right badge and separate task %q not found:\n%s",
		heading,
		description,
		frame,
	)
}

// checkPaneLayout compares the rendered rows of the two pane headings.
func checkPaneLayout(frame watch.Frame, layout string) error {
	const wide, stacked = "wide", "stacked"
	list, history := frame.PaneRows()
	if list >= 0 && history >= 0 && (layout == wide && list == history || layout == stacked && list < history) {
		return nil
	}
	return fmt.Errorf("watch panes are not %s (list row %d, history row %d):\n%s", layout, list, history, frame)
}

// watchScreenAnchor records the visible passage row once the unseen-row count has advanced.
func watchScreenAnchor(frame watch.Frame, marker string, minimum int) (any, error) {
	row := frame.Row(marker)
	below, err := frame.UnseenRows()
	if row < 0 || err != nil || below <= minimum {
		return nil, fmt.Errorf("watch passage %q: row=%d, unseen rows=%d, want greater than %d:\n%s",
			marker, row, below, minimum, frame)
	}
	return map[string]int{"row": row, "below": below}, nil
}

// resizeWatchScreen sends a real terminal size change to the client.
func resizeWatchScreen(ctx context.Context, h *runtimeCase, in struct {
	Columns int `json:"columns"`
	Rows    int `json:"rows"`
},
) (any, error) {
	return struct{}{}, h.screen.Resize(ctx, in.Columns, in.Rows)
}

// keyWatchScreen sends literal terminal input to the watch process running in the PTY.
func keyWatchScreen(ctx context.Context, h *runtimeCase, in struct {
	Key string `json:"key"`
},
) (any, error) {
	return struct{}{}, h.screen.Send(ctx, in.Key)
}

// checkWatchExit waits for the PTY child to exit successfully after the quit key.
func checkWatchExit(ctx context.Context, h *runtimeCase, _ struct{}) (any, error) {
	exit, err := h.screen.ExitState(ctx)
	if err != nil {
		return nil, err
	}
	if !exit.Exited {
		return nil, errors.New("watch terminal process is still running")
	}
	if exit.Status != 0 {
		return nil, fmt.Errorf("watch terminal process exited with status %d", exit.Status)
	}
	return struct{}{}, h.screen.Close(ctx)
}
