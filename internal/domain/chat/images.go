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
	// ID is the immutable attachment identifier; MediaType is its MIME type.
	ID, MediaType string
	// Size is the encoded byte length; Width and Height are image dimensions in pixels.
	Size, Width, Height int32
}

// ImageInput carries bytes at upload and delivery only. A retained part has just an ID on input.
type ImageInput struct {
	// Image carries the attachment metadata or retained ID reference.
	Image
	// Data holds the raw image bytes on upload, or nil when referencing a retained part.
	Data []byte
}

// ImageLimits bounds a complete message for a single model and operation.
type ImageLimits struct {
	// Count is the maximum number of images allowed in the message.
	Count int32
	// Bytes is the maximum combined byte size allowed across all images in the message.
	Bytes int32
}

// ImageBudget returns zero without positive evidence for the selected model and operation.
func (c Capabilities) ImageBudget(choice Selection, steer bool) ImageLimits {
	count := c.ImageCounts[choice.Model]
	if count <= 0 || c.ImageBytes <= 0 || steer && (!c.Steer || !c.SteerImages) {
		return ImageLimits{}
	}
	return ImageLimits{
		Count: int32(min(MaxImages, count)),
		Bytes: min(MaxTotalBytes, c.ImageBytes),
	}
}

// Check rechecks a complete message against a fresh capability snapshot.
func (limits ImageLimits) Check(images []Image) error {
	if len(images) == 0 {
		return nil
	}
	if limits.Count <= 0 {
		return errors.New("images unavailable for this model or operation")
	}
	if len(images) > int(limits.Count) {
		return fmt.Errorf("at most %d images per message", limits.Count)
	}
	for _, part := range images {
		limits.Bytes -= part.Size
		if limits.Bytes < 0 {
			return errors.New("combined images exceed the available upload limit")
		}
	}
	return nil
}

// CheckGroup applies one image allowance across all members.
func (limits ImageLimits) CheckGroup(group []Message) error {
	var images []Image
	for _, m := range group {
		images = append(images, m.Images...)
	}
	return limits.Check(images)
}

// hostImageLimits bounds provisional uploads before a model is known.
func hostImageLimits() ImageLimits {
	return ImageLimits{
		Count: MaxImages,
		Bytes: MaxTotalBytes,
	}
}

// ImageBudget uses host limits for non-steering input while startup is still discovering capabilities.
func (s State) ImageBudget(steer bool) ImageLimits {
	caps := s.Controls.Capabilities
	if !steer && s.Status == Starting && caps.Revision == 0 {
		return hostImageLimits()
	}
	choice := caps.Effective.OrEmpty()
	if !steer {
		choice = s.Controls.Desired.OrElse(choice)
	}
	return caps.ImageBudget(choice, steer)
}

// ResolveImages resolves item-scoped edit references and validates new uploads against the admission budget.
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
	// A subset of the original parts needs no upload approval. Dispatch checks the live model.
	if kind == Edit && !hasUploads {
		return parts, nil
	}
	if kind == Native {
		return nil, errors.New("native commands do not accept images")
	}
	return parts, s.ImageBudget(kind == Steer).Check(parts)
}
