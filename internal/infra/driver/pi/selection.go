package pi

import (
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
)

// SavedSelections reads the original named agent, model, and thinking level without resolving native defaults.
func SavedSelections(saved driver.SavedLaunch) (driver.LaunchSelection, error) {
	var snapshot launch.Snapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return driver.LaunchSelection{}, err
	}
	var agent, model, provider, thinking common.Selector
	for flag, operand := range common.Operands(launch.BuildArgs(snapshot, "", false), classifySelectionOperand) {
		switch flag {
		case launch.ArgSubagent:
			const fileArg = "@"
			value := operand.SelectorValue(true)
			if !operand.Attached && strings.HasPrefix(value, fileArg) {
				value = ""
			}
			agent.Add(value)
		case launch.ArgModel:
			model.Add(operand.SelectorValue(false))
		case launch.ArgProvider:
			provider.Add(operand.SelectorValue(false))
		case launch.ArgThinking:
			thinking.Add(operand.SelectorValue(false))
		}
	}
	return driver.LaunchSelection{
		BackendAgent: agent.Value(),
		Model:        modelSelection(model.Value(), provider),
		Thinking:     thinking.Value(),
	}, nil
}

// classifySelectionOperand distinguishes Pi core literal values from the extension flag for a named agent.
func classifySelectionOperand(flag string) common.OperandMode {
	if flag == launch.ArgSubagent {
		return common.NonFlagOperand
	}
	if flag == launch.ArgFork || launch.ConsumesLiteral(flag) {
		return common.LiteralOperand
	}
	return common.NoOperand
}

// modelSelection preserves a simple split selector and leaves uncertain qualification unknown.
func modelSelection(model string, provider common.Selector) string {
	if model == "" || !provider.Seen() {
		return model
	}
	const separator = "/"
	name := provider.Value()
	if name == "" || strings.ContainsAny(name, "/ \t\r\n") || strings.ContainsAny(model, " \t\r\n*?[]") {
		return ""
	}
	if prefix, suffix, qualified := strings.Cut(model, separator); qualified {
		if suffix != "" && strings.EqualFold(prefix, name) {
			return model
		}
		return ""
	}
	return name + separator + model
}
