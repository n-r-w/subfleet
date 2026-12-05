package pi

import (
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/driver/pi/launch"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// SavedSelections reads the original named agent and model without resolving native defaults.
func SavedSelections(saved operator.SavedLaunch) (operator.LaunchSelection, error) {
	var snapshot launch.Snapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return operator.LaunchSelection{}, err
	}
	var agent, model, provider common.Selector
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
		}
	}
	return operator.LaunchSelection{
		BackendAgent: agent.Value(),
		Model:        modelSelection(model.Value(), provider),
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
