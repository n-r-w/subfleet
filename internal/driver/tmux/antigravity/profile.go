package antigravity

import (
	"bufio"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
)

// Profile recognizes Antigravity's interactive transcript and status protocol.
type Profile struct{}

var _ tmux.Profile = Profile{}

const (
	logFlag      = "--log-file" // logFlag selects the driver's private readiness log.
	agentFlag    = "--agent"    // agentFlag selects the immutable role definition.
	resumeFlag   = "--resume"   // resumeFlag selects the saved native conversation.
	settingsFlag = "--settings" // settingsFlag passes the selected workspace.
	effortFlag   = "--effort"   // effortFlag selects the reasoning effort.
	modeFlag     = "--mode"     // modeFlag selects the native interaction mode.
)

// ValidateExtraArgs rejects options that would replace the interactive protocol or its selected role.
func (Profile) ValidateExtraArgs(args []string, agentSelected bool) error {
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "--", "--prompt", "--print", "--headless", "--non-interactive", resumeFlag, settingsFlag, logFlag:
			return fmt.Errorf("extra_args cannot override the Antigravity terminal launch: %q", arg)
		case agentFlag:
			if agentSelected {
				return fmt.Errorf("extra_args cannot override the Antigravity role agent: %q", arg)
			}
		}
		if strings.HasPrefix(name, "-p") {
			return fmt.Errorf("extra_args cannot select Antigravity batch mode: %q", arg)
		}
	}
	return nil
}

// AgentNames returns explicit native file selections without interpreting unrelated CLI flags.
func (Profile) AgentNames(agent string, args []string) []string {
	if agent != "" {
		return []string{agent}
	}
	var names []string
	for i, arg := range args {
		flag, value, assigned := strings.Cut(arg, "=")
		if flag != agentFlag {
			continue
		}
		if !assigned && i+1 < len(args) {
			value = args[i+1]
		}
		if value != "" && !strings.HasPrefix(value, "-") {
			names = append(names, value)
		}
	}
	return names
}

// Arguments builds direct argv for the selected interactive conversation and role.
func (p Profile) Arguments(launch tmux.LaunchContext) ([]string, error) {
	if err := p.ValidateExtraArgs(launch.ExtraArgs, launch.Agent != ""); err != nil {
		return nil, err
	}
	settings, err := json.Marshal(map[string][]string{"trustedWorkspaces": {launch.CWD}})
	if err != nil {
		return nil, fmt.Errorf("encode Antigravity workspace settings: %w", err)
	}
	const permissions = "--dangerously-skip-permissions"
	args := []string{permissions, settingsFlag, string(settings)}
	for _, arg := range [][2]string{
		{logFlag, launch.LogPath},
		{common.ModelFlag, launch.Model},
		{effortFlag, launch.Effort},
		{modeFlag, launch.Mode},
		{agentFlag, launch.Agent},
		{resumeFlag, launch.BackendID},
	} {
		if arg[1] != "" {
			args = append(args, arg[:]...)
		}
	}
	return append(args, launch.ExtraArgs...), nil
}

// Selections reads the explicit choices without choosing between conflicting occurrences.
func (Profile) Selections(agent, model string, extraArgs []string) (selectedAgent, selectedModel string) {
	var agents, models common.Selector
	if agent != "" {
		agents.Add(agent)
	}
	if model != "" {
		models.Add(model)
	}
	for flag, operand := range common.Operands(extraArgs, classifySelectionOperand) {
		switch flag {
		case agentFlag:
			agents.Add(operand.SelectorValue(true))
		case common.ModelFlag:
			models.Add(operand.SelectorValue(false))
		}
	}
	return agents.Value(), models.Value()
}

// classifySelectionOperand recognizes Antigravity options that take literal values.
func classifySelectionOperand(flag string) common.OperandMode {
	const interactivePrompt, shortInteractivePrompt = "--prompt-interactive", "-i"
	switch flag {
	case agentFlag, common.ModelFlag, settingsFlag, resumeFlag, logFlag, effortFlag, modeFlag,
		interactivePrompt, shortInteractivePrompt:
		return common.LiteralOperand
	default:
		return common.NoOperand
	}
}

// promptMarker identifies the native editor rather than model output alone.
var promptMarker = regexp.MustCompile(`(?m)(?:^|[\s│┃])>(?:[ \t]|$)`)

// startupOverlay identifies prompt-like screens that cannot accept input yet.
var startupOverlay = regexp.MustCompile(`(?i)Signing in\.{3}|esc to dismiss`)

// launchBlocker identifies native startup errors that require intervention rather than waiting.
var launchBlocker = regexp.MustCompile(`(?i)Agent Not Found|Do you trust the contents of this project\?`)

// Ready checks the visible editor and the startup refresh marker for new panes.
func (Profile) Ready(screen, logPath string) (tmux.Readiness, error) {
	for line := range strings.SplitSeq(screen, "\n") {
		if launchBlocker.MatchString(line) {
			return tmux.Readiness{}, fmt.Errorf("blocked Antigravity startup: %s", line)
		}
	}
	const shortcuts, editor = "? for shortcuts", "waiting for the Antigravity editor"
	usable := strings.Contains(screen, shortcuts) && promptMarker.MatchString(screen) &&
		!startupOverlay.MatchString(screen)
	if logPath == "" {
		return tmux.Readiness{
			Ready:      usable,
			WaitingFor: editor,
		}, nil
	}
	refreshed, detail, err := loginEvidence(logPath)
	if err != nil {
		return tmux.Readiness{}, err
	}
	if !refreshed {
		return tmux.Readiness{
			Ready:      false,
			WaitingFor: detail,
		}, nil
	}
	return tmux.Readiness{
		Ready:      usable,
		WaitingFor: editor,
	}, nil
}

// launchDiagnostic recognizes native error or fatal log lines without including the whole pane or log.
var launchDiagnostic = regexp.MustCompile(`^[EF]\d{4}\s`)

// loginEvidence looks for completed initialization and retains the latest native startup diagnostic.
func loginEvidence(logPath string) (_ bool, _ string, err error) {
	//nolint:gosec // This path is the tmux driver's private per-launch log.
	file, err := os.Open(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, fmt.Sprintf("waiting for Antigravity startup log %q", logPath), nil
	}
	if err != nil {
		return false, "", fmt.Errorf("open Antigravity startup log: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	const login = "Experiments refreshed after login"
	scanner := bufio.NewScanner(file)
	var detail string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, login) {
			return true, "", nil
		}
		if launchDiagnostic.MatchString(line) {
			detail = line
		}
	}
	if detail == "" {
		detail = "waiting for Antigravity login refresh"
	}
	return false, detail, scanner.Err()
}

// ValidatePrompt rejects an input that would close the managed conversation instead of starting a turn.
func (Profile) ValidatePrompt(prompt string) error {
	const exit = "/exit"
	if strings.TrimSpace(prompt) == exit {
		return fmt.Errorf("command %q closes the managed Antigravity pane", exit)
	}
	return nil
}
