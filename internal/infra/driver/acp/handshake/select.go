package handshake

import (
	"context"
	"fmt"
	"slices"
)

// selectType identifies ACP ConfigOption entries that enumerate discrete choices.
const selectType = "select"

// SelectOption resolves standard and provider-specific IDs in current readback.
func SelectOption(options []ConfigOption, category string, fallbacks map[string][]string) ConfigOption {
	opt, _ := findOption(options, category, category, fallbacks[category]...)
	return opt
}

// Values returns only explicit select choices, including grouped ACP options.
func (opt ConfigOption) Values() []string {
	if opt.Type != selectType || opt.ID == "" {
		return nil
	}
	var result []string
	for _, entry := range opt.Options {
		if entry.Value != "" {
			result = append(result, entry.Value)
		}
		for _, sub := range entry.Options {
			if sub.Value != "" {
				result = append(result, sub.Value)
			}
		}
	}
	return result
}

// Select returns only fresh readback; a successful RPC is not itself confirmation.
func (opt ConfigOption) Select(ctx context.Context, call CallFunc, id, value string) ([]ConfigOption, error) {
	if opt.ID == "" || !slices.Contains(opt.Values(), value) {
		return nil, fmt.Errorf("ACP option %q does not offer %q", opt.ID, value)
	}
	return setConfigOption(ctx, call, id, nil, opt.ID, value)
}
