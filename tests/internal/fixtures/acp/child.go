//go:build integration

package acp

import (
	"testing"
	"time"
)

// RunChild stays alive in a detached session until terminated by launch-marker process-tree teardown.
func RunChild(t *testing.T) {
	t.Helper()
	time.Sleep(60 * time.Second)
}
