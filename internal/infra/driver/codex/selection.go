package codex

import (
	"encoding/json/v2"
	"regexp"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// SavedSelections reads the original Codex model and thinking level, preferring RPC values over CLI config.
func SavedSelections(saved driver.SavedLaunch) (driver.LaunchSelection, error) {
	var snapshot launch.Snapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return driver.LaunchSelection{}, err
	}
	model := snapshot.Model
	thinking := snapshot.Effort
	if model == "" || thinking == "" {
		cliModel, cliEffort := cliSelections(snapshot.ExtraArgs)
		if model == "" {
			model = cliModel
		}
		if thinking == "" {
			thinking = cliEffort
		}
	}
	if strings.TrimSpace(model) == "" {
		model = ""
	}
	if strings.TrimSpace(thinking) == "" {
		thinking = ""
	}
	return driver.LaunchSelection{
		BackendAgent: "",
		Model:        model,
		Thinking:     thinking,
	}, nil
}

// cliSelections recognizes only unambiguous top-level model and reasoning effort assignments in saved config options.
func cliSelections(args []string) (selectedModel, selectedEffort string) {
	const endOptions, modelKey, effortKey = "--", "model", "model_reasoning_effort"
	var model, effort common.Selector
	for i := 0; i < len(args) && args[i] != endOptions; i++ {
		assignment, end, ok := launch.ConfigOperand(args, i)
		if !ok {
			if i+1 < len(args) && args[i+1] != endOptions && takesCLILiteral(args[i]) {
				i++
			}
			continue
		}
		if args[end] == endOptions {
			break
		}
		i = end
		key, value, assigned := strings.Cut(assignment, "=")
		key = strings.TrimSpace(key)
		switch {
		case key == modelKey && assigned:
			model.Add(configStringValue(value))
		case strings.HasPrefix(key, modelKey+"."):
			// A nested assignment under model does not establish a scalar selection.
			model.Add("")
		case key == effortKey && assigned:
			effort.Add(configStringValue(value))
		case strings.HasPrefix(key, effortKey+"."):
			// A nested assignment under model_reasoning_effort does not establish a scalar selection.
			effort.Add("")
		}
	}
	return model.Value(), effort.Value()
}

// takesCLILiteral recognizes separate operands of unrelated root CLI options.
func takesCLILiteral(flag string) bool {
	switch flag {
	case "--image", "-i", "--model", "-m", "--local-provider", "--cd", "-C", "--add-dir", "--enable", "--disable":
		return true
	default:
		return false
	}
}

// bareConfigValue requires qualification for digit-leading identifiers to exclude TOML numbers and dates.
var bareConfigValue = regexp.MustCompile(`^(?:[A-Za-z]|[0-9][A-Za-z0-9._-]*/[A-Za-z0-9])[A-Za-z0-9._:/-]*$`)

// basicConfigString limits unquoting to the escapes shared by Go and TOML basic strings.
var basicConfigString = regexp.MustCompile(
	`^"(?:[^"\\\x00-\x08\x0a-\x1f\x7f]|\\(?:["\\btnfr]|u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}))*"$`,
)

// literalConfigString matches one TOML literal string; backslashes are part of the value.
var literalConfigString = regexp.MustCompile(`^'[^'\x00-\x08\x0a-\x1f\x7f]*'$`)

// configStringValue accepts established string forms without interpreting any other TOML values.
func configStringValue(raw string) string {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "true", "false", "inf", "nan":
		return ""
	}
	switch {
	case bareConfigValue.MatchString(raw):
		return raw
	case literalConfigString.MatchString(raw):
		return raw[1 : len(raw)-1]
	case basicConfigString.MatchString(raw):
		value, err := strconv.Unquote(raw)
		if err == nil {
			return value
		}
	}
	return ""
}
