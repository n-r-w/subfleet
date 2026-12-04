package common

import "os"

// ReadInstructions joins authored inline instructions and optional file contents without changing either.
func ReadInstructions(inline, path string) (string, error) {
	if path == "" {
		return inline, nil
	}
	contents, err := os.ReadFile(path) //nolint:gosec // The operator owns the validated role instructions path.
	if err != nil {
		return "", err
	}
	if inline == "" || len(contents) == 0 {
		return inline + string(contents), nil
	}
	const separator = "\n\n"
	return inline + separator + string(contents), nil
}
