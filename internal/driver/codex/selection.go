package codex

import (
	"encoding/json/v2"
	"regexp"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/driver/codex/launch"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// SavedSelections reads the original Codex model, giving an explicit RPC model priority over CLI config.
func SavedSelections(saved operator.SavedLaunch) (operator.LaunchSelection, error) {
	var snapshot launch.Snapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return operator.LaunchSelection{}, err
	}
	model := snapshot.Model
	if model == "" {
		model = cliModel(snapshot.ExtraArgs)
	}
	if strings.TrimSpace(model) == "" {
		return operator.LaunchSelection{}, nil
	}
	return operator.LaunchSelection{
		BackendAgent: "",
		Model:        model,
	}, nil
}

// cliModel recognizes only an unambiguous top-level model assignment in saved config options.
func cliModel(args []string) string {
	const endOptions, modelKey = "--", "model"
	var model common.Selector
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
		if key == modelKey && assigned {
			model.Add(configModelValue(value))
		} else if strings.HasPrefix(key, modelKey+".") {
			// A nested assignment under model does not establish a scalar selection.
			model.Add("")
		}
	}
	return model.Value()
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

// bareModel requires qualification for digit-leading identifiers to exclude TOML numbers and dates.
var bareModel = regexp.MustCompile(`^(?:[A-Za-z]|[0-9][A-Za-z0-9._-]*/[A-Za-z0-9])[A-Za-z0-9._:/-]*$`)

// basicModelString limits unquoting to the escapes shared by Go and TOML basic strings.
var basicModelString = regexp.MustCompile(
	`^"(?:[^"\\\x00-\x08\x0a-\x1f\x7f]|\\(?:["\\btnfr]|u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}))*"$`,
)

// literalModelString matches one TOML literal string; backslashes are part of the value.
var literalModelString = regexp.MustCompile(`^'[^'\x00-\x08\x0a-\x1f\x7f]*'$`)

// configModelValue accepts established string forms without interpreting any other TOML values.
func configModelValue(raw string) string {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "true", "false", "inf", "nan":
		return ""
	}
	switch {
	case bareModel.MatchString(raw):
		return raw
	case literalModelString.MatchString(raw):
		return raw[1 : len(raw)-1]
	case basicModelString.MatchString(raw):
		value, err := strconv.Unquote(raw)
		if err == nil {
			return value
		}
	}
	return ""
}
