//go:build !integration

package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSavedSelector distinguishes a saved selector from conflicts, operands, and positional text.
func TestSavedSelector(t *testing.T) {
	t.Parallel()
	const full, other = "fixture-provider/full-model", "other-model"
	const prompt = "--prompt-text"
	// Arrange launch facts containing only explicit selectors and opaque operands.
	for _, tc := range []struct {
		name, primary, want string
		args                []string
	}{
		{name: "none", primary: "", want: "", args: nil},
		{name: "explicit", primary: "", want: full, args: []string{ModelFlag, full}},
		{name: "explicit agrees with role", primary: full, want: full, args: []string{ModelFlag, full}},
		{name: "conflict", primary: full, want: "", args: []string{ModelFlag, other}},
		{name: "conflicting arguments", primary: "", want: "", args: []string{ModelFlag, full, ModelFlag, other}},
		{name: "unestablished shorthand", primary: full, want: "", args: []string{ModelFlag + "=" + other}},
		{name: "missing operand", primary: full, want: "", args: []string{ModelFlag}},
		{name: "option is an operand", primary: full, want: full, args: []string{prompt, ModelFlag, other}},
		{name: "past end of options", primary: full, want: full, args: []string{"--", ModelFlag, other}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by interpreting the stored arguments, without asking a backend.
			var selector Selector
			if tc.primary != "" {
				selector.Add(tc.primary)
			}
			for flag, operand := range Operands(tc.args, func(flag string) OperandMode {
				if flag == prompt || flag == ModelFlag {
					return LiteralOperand
				}
				return NoOperand
			}) {
				if flag == ModelFlag {
					selector.Add(operand.SelectorValue(false))
				}
			}
			// Assert that only an established selector is shown, without shortening it.
			require.Equal(t, tc.want, selector.Value())
		})
	}
}
