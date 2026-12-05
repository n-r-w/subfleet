package pi

import (
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// argProvider selects the model provider separately from the model.
const argProvider = "--provider"

// SavedSelections reads the original named agent and model without resolving native defaults.
func SavedSelections(saved operator.SavedLaunch) (operator.LaunchSelection, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return operator.LaunchSelection{}, err
	}
	var agent, model, provider common.Selector
	for flag, operand := range common.Operands(snapshot.Args, classifySelectionOperand) {
		switch flag {
		case argSubagent:
			const fileArg = "@"
			value := operand.SelectorValue(true)
			if !operand.Attached && strings.HasPrefix(value, fileArg) {
				value = ""
			}
			agent.Add(value)
		case argModel:
			model.Add(operand.SelectorValue(false))
		case argProvider:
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
	if flag == argSubagent {
		return common.NonFlagOperand
	}
	if flag == argFork || consumesPiLiteral(flag) {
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
