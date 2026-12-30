//go:build !integration

package chat

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestCorrectionEditUnavailable distinguishes stale correction edits from duplicate operation IDs.
func TestCorrectionEditUnavailable(t *testing.T) {
	t.Parallel()
	// Arrange a live original reply with one saved correction.
	var s State
	s.Status, s.Version.AttemptID, s.Delivery, s.Epoch = Working, 1, execution.Acknowledged, 2
	var c Correction
	c.ID, c.AttemptID, c.Disposition = "correction", 1, Admitted
	var req Request
	req.CorrectionID, req.EditOwner = c.ID, "editor"

	// Act by opening an edit after the write was authorized.
	c.WriteAuthorized = true
	next, err := c.Mutate(s, SteerHold, req)
	// Assert the late edit cannot change saved state or be mistaken for an intent mismatch.
	require.ErrorIs(t, err, ErrCorrectionUnavailable)
	require.NotErrorIs(t, err, ErrConflict)
	require.Equal(t, c, next)

	// Arrange a newer edit hold acquired before authorization.
	c.WriteAuthorized = false
	c.EditOwner, c.EditRevision = req.EditOwner, 1
	req.Text = "stale draft"
	// Act by saving with the stale revision.
	next, err = c.Mutate(s, SteerSave, req)
	// Assert the stale save cannot overwrite the saved correction.
	require.ErrorIs(t, err, ErrCorrectionUnavailable)
	require.NotErrorIs(t, err, ErrConflict)
	require.Equal(t, c, next)
}

// TestCorrectionSave checks the whole replacement against the confirmed model without releasing a rejected hold.
func TestCorrectionSave(t *testing.T) {
	t.Parallel()
	// Arrange a correction held for editing after effective image support was lost.
	var s State
	s.Status, s.Delivery, s.Epoch, s.Version.AttemptID = Working, execution.Acknowledged, 3, 5
	s.Controls.Capabilities.Revision, s.Controls.Capabilities.Steer, s.Controls.Capabilities.SteerImages = 9, true, true
	s.Controls.Capabilities.Effective = mo.Some(Selection{
		Model:    "text-only",
		Thinking: "",
	})
	s.Controls.Desired = mo.Some(Selection{
		Model:    "vision",
		Thinking: "",
	})
	s.Controls.Capabilities.Images = map[string]ImageLimits{
		"vision": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
	}
	var correction Correction
	correction.ID, correction.AttemptID, correction.Disposition = "correction", s.Version.AttemptID, Admitted
	correction.EditOwner, correction.EditRevision, correction.Text = "editor", 4, "saved"
	image := Image{
		ID:        "retained",
		MediaType: "image/png",
		Size:      10,
		Width:     1,
		Height:    1,
	}
	correction.Images = []Image{image}
	var save Request
	save.CorrectionID, save.EditOwner = correction.ID, correction.EditOwner
	save.Revision, save.Text = correction.EditRevision, "updated"
	save.Images = []ImageInput{{Image: image, Data: nil}}

	// Act by attempting to retain the incompatible image, then by removing it.
	unchanged, err := correction.Mutate(s, SteerSave, save)
	// Assert the rejected save preserves the original body, revision and hold.
	require.Error(t, err)
	require.Equal(t, correction, unchanged)
	save.Images = nil
	next, err := correction.Mutate(s, SteerSave, save)
	// Assert the replacement uses the same operation and releases the hold at a newer revision.
	require.NoError(t, err)
	require.Equal(t, correction.ID, next.ID)
	require.Equal(t, correction.EditRevision+1, next.EditRevision)
	require.Empty(t, next.EditOwner)
	require.Equal(t, "updated", next.Text)
}
