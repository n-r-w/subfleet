//go:build integration

package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// CaseWorkdirs measures case aliasing before setting up the peer's projects.
func (h *Fixture) CaseWorkdirs(ctx context.Context, in struct {
	Insensitive bool `json:"insensitive"`
},
) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	upper := filepath.Join(h.dir, "CaseProject")
	lower := filepath.Join(h.dir, "caseproject")
	if err := os.Mkdir(upper, 0o700); err != nil {
		return nil, err
	}
	created, err := os.Stat(upper)
	if err != nil {
		return nil, err
	}
	alias, lookupErr := os.Stat(lower)
	switch {
	case lookupErr == nil && os.SameFile(created, alias):
		if !in.Insensitive {
			h.t.Skip("test volume does not support two case-distinct directories")
		}
	case errors.Is(lookupErr, os.ErrNotExist):
		if in.Insensitive {
			h.t.Skip("test volume does not resolve alternate case spellings")
		}
		if err := os.Mkdir(lower, 0o700); err != nil {
			return nil, err
		}
	case lookupErr != nil:
		return nil, lookupErr
	default:
		return nil, errors.New("alternate fixture path unexpectedly names a distinct existing directory")
	}
	if err := os.WriteFile(filepath.Join(upper, "scenario"), nil, 0o600); err != nil {
		return nil, err
	}
	if !in.Insensitive {
		if err := os.WriteFile(filepath.Join(lower, "scenario"), nil, 0o600); err != nil {
			return nil, err
		}
	}
	return map[string]string{"upper": upper, "lower": lower}, nil
}

// ObserveProbes reports the physical current directories recorded by the controlled version probes.
func (*Fixture) ObserveProbes(ctx context.Context, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(in.CWD, "codex-version-workspaces"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"paths": strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")}, nil
}
