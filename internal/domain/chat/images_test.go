//go:build !integration

package chat

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestImageLimits checks support independently of both published ceilings.
func TestImageLimits(t *testing.T) {
	t.Parallel()
	// Arrange an unsupported model and three kinds of supported limits.
	unsupported := ImageLimits{}
	unbounded := ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.None[int32](),
	}
	message := ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.Some[int32](20),
		MaxPerRequest: mo.None[int32](),
	}
	request := ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.Some[int32](10),
	}
	// Act and assert each ceiling is enforced on its own and passes at equality.
	require.NoError(t, unsupported.Check(0))
	require.Error(t, unsupported.Check(1))
	require.NoError(t, unbounded.Check(100))
	require.NoError(t, message.Check(20))
	require.Error(t, message.Check(21))
	require.NoError(t, request.Check(10))
	require.Error(t, request.Check(11))

	// Act by combining snapshots that publish different limits.
	both := message.Intersect(request)
	// Assert only published ceilings are kept and narrower limits win.
	require.Equal(t, ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.Some[int32](20),
		MaxPerRequest: mo.Some[int32](10),
	}, both)
	require.Equal(t, both, both.Intersect(ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.Some[int32](30),
		MaxPerRequest: mo.Some[int32](12),
	}))
	require.Equal(t, unsupported, both.Intersect(unsupported))
}

// TestImageBudget checks provisional admission and model selection by operation.
func TestImageBudget(t *testing.T) {
	t.Parallel()
	// Arrange a cold-start chat with no discovery.
	var s State
	s.Status = Starting
	// Act and assert that only ordinary input gets provisional unlimited support.
	require.True(t, s.ImageBudget(false).Supported)
	require.NoError(t, s.ImageBudget(false).Check(100))
	require.False(t, s.ImageBudget(true).Supported)

	// Arrange discovery with a vision model effective and a text model desired.
	caps := &s.Controls.Capabilities
	caps.Revision, caps.Steer, caps.SteerImages = 1, true, true
	caps.Effective = mo.Some(Selection{
		Model:    "vision",
		Thinking: "",
	})
	caps.Images = map[string]ImageLimits{
		"vision": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
	}
	s.Controls.Desired = mo.Some(Selection{
		Model:    "text",
		Thinking: "",
	})
	// Act and assert that ordinary input stops using the startup budget; steering uses the effective model.
	require.False(t, s.ImageBudget(false).Supported)
	require.True(t, s.ImageBudget(true).Supported)

	// Arrange a queued image and a retain-only edit under the newly desired text model.
	photo := Image{
		ID:        "part",
		MediaType: "image/png",
		Size:      1,
		Width:     1,
		Height:    1,
	}
	m := s.NewMessage("queued", []Image{photo})
	s.Queue = []Message{m}
	var req Request
	req.ItemID, req.Revision = m.ID, m.Revision
	reference := Image{
		ID:        "part",
		MediaType: "",
		Size:      0,
		Width:     0,
		Height:    0,
	}
	req.Images = []ImageInput{{Image: reference, Data: nil}}
	// Act by resolving the retain-only edit.
	retained, err := s.ResolveImages(Edit, req)
	// Assert existing parts can be retained without fresh upload approval.
	require.NoError(t, err)
	require.Equal(t, []Image{photo}, retained)

	// Arrange the same edit with a fresh upload.
	req.Images = append(req.Images, ImageInput{
		Image: photo,
		Data:  []byte{1},
	})
	// Act by resolving the edit with the new image.
	_, err = s.ResolveImages(Edit, req)
	// Assert new uploads still require approval.
	require.Error(t, err)
}
