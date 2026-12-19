// Package common supplies lightweight helpers shared across backend drivers.
package common

import (
	"iter"
	"strings"
)

// ModelFlag names the explicit model selector used by terminal argument builders.
const ModelFlag = "--model"

// Operand is the saved value of a recognized CLI option.
type Operand struct {
	// Value is the option's parsed operand string, possibly empty.
	Value string
	// Attached reports whether the operand was supplied using --flag=value syntax.
	Attached bool
}

// SelectorValue omits flag-shaped operands and attached syntax unless the driver recognizes it.
func (o Operand) SelectorValue(allowAttached bool) string {
	if (o.Attached && !allowAttached) || strings.HasPrefix(o.Value, "-") {
		return ""
	}
	return o.Value
}

// OperandMode describes which tokens an option can consume.
type OperandMode uint8

const (
	// NoOperand marks an option with no operand worth inspecting.
	NoOperand OperandMode = iota
	// LiteralOperand may look like an option itself.
	LiteralOperand
	// NonFlagOperand cannot consume the next option as its value.
	NonFlagOperand
)

// Operands visits recognized options without interpreting values or text after the option delimiter.
func Operands(args []string, mode func(string) OperandMode) iter.Seq2[string, Operand] {
	return func(yield func(string, Operand) bool) {
		const endOptions = "--"
		for i := 0; i < len(args) && args[i] != endOptions; i++ {
			flag, value, attached := strings.Cut(args[i], "=")
			operand := mode(flag)
			if operand == NoOperand {
				continue
			}
			if !attached && i+1 < len(args) &&
				(operand == LiteralOperand || !strings.HasPrefix(args[i+1], "-")) {
				i++
				value = args[i]
			}
			if !yield(flag, Operand{
				Value:    value,
				Attached: attached,
			}) {
				return
			}
		}
	}
}

// Selector retains an explicit value only if every occurrence establishes the same nonempty value.
type Selector struct {
	// value holds the single agreed nonempty selection seen so far.
	value string
	// uncertain is set after an empty or conflicting occurrence invalidates the selection.
	uncertain bool
}

// Add records one occurrence, with an empty value marking an uncertain interpretation.
func (s *Selector) Add(value string) {
	if strings.TrimSpace(value) == "" || (s.value != "" && s.value != value) {
		s.uncertain = true
		return
	}
	s.value = value
}

// Value returns the unambiguous original value, if one is known.
func (s Selector) Value() string {
	if s.uncertain {
		return ""
	}
	return s.value
}

// Seen reports whether any explicit occurrence contributed to the selection.
func (s Selector) Seen() bool { return s.value != "" || s.uncertain }
