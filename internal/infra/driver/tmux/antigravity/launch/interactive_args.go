// Package launch validates and builds Antigravity CLI arguments and extracts selections.
package launch

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// ArgsInput holds Antigravity-specific selections and paths for building interactive CLI arguments.
type ArgsInput struct {
	CWD       string   // CWD is the trusted workspace directory passed to --settings.
	LogPath   string   // LogPath selects the private startup log file for readiness detection.
	BackendID string   // BackendID identifies the conversation to resume, if any.
	Model     string   // Model selects the configured model flag value.
	Effort    string   // Effort selects the configured reasoning effort flag value.
	Mode      string   // Mode selects the native interactive mode flag value.
	Agent     string   // Agent selects the managed or native agent definition name.
	ExtraArgs []string // ExtraArgs appends operator-configured CLI arguments verbatim.
}

// Antigravity CLI flags used for launch construction and validation.
const (
	logFlag      = "--log-file" // logFlag selects the driver's private readiness log.
	agentFlag    = "--agent"    // agentFlag selects the immutable role definition.
	resumeFlag   = "--resume"   // resumeFlag selects the saved native conversation.
	settingsFlag = "--settings" // settingsFlag passes the selected workspace.
	effortFlag   = "--effort"   // effortFlag selects the reasoning effort.
	modeFlag     = "--mode"     // modeFlag selects the native interaction mode.
)

// ValidateExtraArgs rejects options that would replace the interactive protocol or its selected role.
func ValidateExtraArgs(args []string, agentSelected bool) error {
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

// ExtractAgentNames returns explicit native file selections without interpreting unrelated CLI flags.
func ExtractAgentNames(agent string, args []string) []string {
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

// BuildArguments builds direct argv for the selected interactive conversation and role.
func BuildArguments(input ArgsInput) ([]string, error) {
	settings, err := json.Marshal(map[string][]string{"trustedWorkspaces": {input.CWD}})
	if err != nil {
		return nil, fmt.Errorf("encode Antigravity workspace settings: %w", err)
	}
	const permissions = "--dangerously-skip-permissions"
	args := []string{permissions, settingsFlag, string(settings)}
	for _, arg := range [][2]string{
		{logFlag, input.LogPath},
		{common.ModelFlag, input.Model},
		{effortFlag, input.Effort},
		{modeFlag, input.Mode},
		{agentFlag, input.Agent},
		{resumeFlag, input.BackendID},
	} {
		if arg[1] != "" {
			args = append(args, arg[:]...)
		}
	}
	return append(args, input.ExtraArgs...), nil
}

// ExtractSelections reads the explicit choices without choosing between conflicting occurrences.
func ExtractSelections(agent, model, effort string, extraArgs []string) driver.LaunchSelection {
	var agents, models, efforts common.Selector
	if agent != "" {
		agents.Add(agent)
	}
	if model != "" {
		models.Add(model)
	}
	if effort != "" {
		efforts.Add(effort)
	}
	for flag, operand := range common.Operands(extraArgs, classifySelectionOperand) {
		switch flag {
		case agentFlag:
			agents.Add(operand.SelectorValue(true))
		case common.ModelFlag:
			models.Add(operand.SelectorValue(false))
		case effortFlag:
			efforts.Add(operand.SelectorValue(false))
		}
	}
	return driver.LaunchSelection{
		BackendAgent: agents.Value(),
		Model:        models.Value(),
		Thinking:     efforts.Value(),
	}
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
