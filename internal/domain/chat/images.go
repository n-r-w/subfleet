package chat

import (
	"errors"
	"fmt"
	"slices"
)

// Host limits apply to the final message, including parts retained by an edit.
const (
	MaxImages     = 4
	MaxImageBytes = 5 << 20
	MaxTotalBytes = 12 << 20
	MaxPixels     = 24_000_000
	PNG           = "image/png"
	JPEG          = "image/jpeg"
)

// Image identifies an immutable part. Projections carry metadata only.
type Image struct {
	ID, MediaType       string
	Size, Width, Height int32
}

// ImageInput carries bytes at upload and delivery only. A retained part has just an ID on input.
type ImageInput struct {
	Image
	Data []byte
}

// ImageBudget returns zero without positive evidence for the selected model and operation.
func (c Capabilities) ImageBudget(choice Selection, steer bool) int32 {
	if steer && (!c.Steer || !c.SteerImages) {
		return 0
	}
	for _, model := range c.Models {
		if model.Name == choice.Model && model.Images {
			return min(MaxTotalBytes, c.ImageBytes)
		}
	}
	return 0
}

// CheckImages rechecks a complete message against a fresh capability snapshot.
func CheckImages(images []Image, budget int32) error {
	if len(images) == 0 {
		return nil
	}
	if budget <= 0 {
		return errors.New("images unavailable for this model or operation")
	}
	if len(images) > MaxImages {
		return fmt.Errorf("at most %d images per message", MaxImages)
	}
	for _, part := range images {
		budget -= part.Size
		if budget < 0 {
			return errors.New("combined images exceed the available upload limit")
		}
	}
	return nil
}

// ResolveImages resolves edit references only against the specified pending item.
func (s State) ResolveImages(kind string, r Request) ([]Image, error) {
	if len(r.Images) == 0 {
		return nil, nil
	}
	var prior []Image
	if kind == Edit {
		for _, m := range s.Queue {
			if m.ID == r.ItemID && m.Revision == r.Revision {
				prior = m.Images
				break
			}
		}
	}
	hasUploads := false
	parts := make([]Image, 0, len(r.Images))
	for _, input := range r.Images {
		part := input.Image
		if input.Data == nil {
			i := slices.IndexFunc(prior, func(v Image) bool { return v.ID == input.ID })
			if i < 0 || slices.Contains(parts, prior[i]) {
				return nil, errors.New("invalid or duplicate queued image reference")
			}
			part = prior[i]
		} else {
			hasUploads = true
		}
		parts = append(parts, part)
	}
	// Retaining stored parts needs no live handle. Dispatch checks the resumed model.
	if s.Status == Released && kind == Edit && !hasUploads {
		return parts, nil
	}
	caps := s.Controls.Capabilities
	choice := caps.Effective.OrEmpty()
	if kind == Native {
		return nil, errors.New("native commands do not accept images")
	}
	if kind != Steer {
		choice = s.Controls.Desired.OrElse(choice)
	}
	return parts, CheckImages(parts, caps.ImageBudget(choice, kind == Steer))
}
