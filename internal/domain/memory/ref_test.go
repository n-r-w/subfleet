//go:build !integration

package memory

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestBlockReferences verifies a CRC-16/CCITT-FALSE vector and distinct block positions.
func TestBlockReferences(t *testing.T) {
	t.Parallel()
	// Arrange a known compact reference and multi-slot delegated blocks.
	a := BlockAnchor{
		Cursor: 183,
		Slot:   0,
		Kind:   BlockAssistant,
	}
	// Act and assert the wire representation independently of round trips.
	require.Equal(t, "mref_Eiq3AQBGbg", a.Reference("orch-42", false))
	for _, kind := range []BlockKind{
		BlockUser, BlockAssistant, BlockThinking, BlockToolCall, BlockToolOutput, BlockOutcome,
	} {
		// Arrange two multi-byte coordinates.
		anchor := BlockAnchor{
			Cursor: 1234567,
			Slot:   132,
			Kind:   kind,
		}
		// Act by decoding the same token for both kinds of read.
		token := anchor.Reference("sf-456", true)
		got, ok := DecodeAnchor(token)
		key, child, valid := DecodeRef(token)
		// Assert position and containing conversation are both preserved.
		require.True(t, ok && valid && child)
		require.Equal(t, anchor, got)
		require.Equal(t, "sf-456", key)
	}
}

// TestConversationReferences verifies the stable formats and rejects noncanonical IDs.
func TestConversationReferences(t *testing.T) {
	t.Parallel()
	// Arrange fixed references that can be copied across consumers.
	const root, child = "mref_EAEOXQ", "mref_GAGH9A"
	// Act by encoding both kinds and decoding a child and a mismatched kind.
	encodedRoot, encodedChild := EncodeRef("orch-1", false), EncodeRef("sf-1", true)
	key, delegated, ok := DecodeRef(child)
	rootKey, rootDelegated, rootOK := DecodeRef(root)
	_, _, wrongKind := DecodeRef(EncodeRef("sf-1", false))
	// Assert the exact format and independently verify canonical validation.
	require.Equal(t, root, encodedRoot)
	require.Equal(t, child, encodedChild)
	require.Equal(t, "sf-1", key)
	require.True(t, delegated)
	require.True(t, ok)
	require.Equal(t, "orch-1", rootKey)
	require.False(t, rootDelegated)
	require.True(t, rootOK)
	require.False(t, wrongKind)
	for _, ref := range []string{
		"sf-1", "mref_?", "mref_YzpvcmNoLTE", "mref_czpzZi0x", "mref_EAEOXA", child + "=", child + "\n",
	} {
		_, _, ok := DecodeRef(ref)
		require.False(t, ok, ref)
	}
	require.True(t, CanonicalDelegatedID("sf-18446744073709551615"))
	for _, id := range []string{"sf-0", "sf-01", "sf--1", "sf-+1", "sf-18446744073709551616", "orch-1"} {
		require.False(t, CanonicalDelegatedID(id), id)
	}
}
