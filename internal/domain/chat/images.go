package chat

import (
	"errors"
	"fmt"
	"slices"

	"github.com/samber/mo"
)

// Image identifies an immutable part. Projections carry metadata only.
type Image struct {
	// ID is the immutable attachment identifier.
	ID string
	// MediaType is the validated image MIME type.
	MediaType string
	// Size is the encoded byte length.
	Size int64
	// Width and Height are pixel dimensions, or zero when unknown.
	Width, Height int32
}

// ImageBlob holds an attachment as stored.
type ImageBlob struct {
	// Data is the original encoded image.
	Data []byte
	// MediaType is the stored MIME type, empty for legacy blobs.
	MediaType string
}

// ImageInput carries bytes at upload and delivery only. A retained part has just an ID on input.
type ImageInput struct {
	// Image carries the attachment metadata or retained ID reference.
	Image
	// Data holds the raw image bytes on upload, or nil when referencing a retained part.
	Data []byte
}

// ImageLimits describes image support and independently published count ceilings.
type ImageLimits struct {
	// Supported reports whether this model and operation accept images.
	Supported bool
	// MaxPerMessage limits images in one native message when published.
	MaxPerMessage mo.Option[int32]
	// MaxPerRequest limits images in one native request when published.
	MaxPerRequest mo.Option[int32]
}

// ImageLimitError reports an attachment set violating model image support or published count ceilings.
type ImageLimitError struct {
	// Reason describes the image support or count violation.
	Reason string
}

// Error returns the image support or published count violation text.
func (e ImageLimitError) Error() string { return e.Reason }

// Check validates the image count of a native message sent in one request.
func (limits ImageLimits) Check(count int) error {
	if count <= 0 {
		return nil
	}
	if !limits.Supported {
		return ImageLimitError{Reason: "images unavailable for this model or operation"}
	}
	if limit, ok := limits.MaxPerMessage.Get(); ok && count > int(limit) {
		return ImageLimitError{Reason: fmt.Errorf("at most %d images per message", limit).Error()}
	}
	if limit, ok := limits.MaxPerRequest.Get(); ok && count > int(limit) {
		return ImageLimitError{Reason: fmt.Errorf("at most %d images per request", limit).Error()}
	}
	return nil
}

// CheckGroup validates the aggregate count in one flattened native message.
func (limits ImageLimits) CheckGroup(group []Message) error {
	count := 0
	for _, m := range group {
		count += len(m.Images)
	}
	return limits.Check(count)
}

// Intersect keeps shared support and the narrower published ceilings.
func (limits ImageLimits) Intersect(other ImageLimits) ImageLimits {
	if !limits.Supported || !other.Supported {
		return ImageLimits{}
	}
	return ImageLimits{
		Supported:     true,
		MaxPerMessage: narrowerImageCeiling(limits.MaxPerMessage, other.MaxPerMessage),
		MaxPerRequest: narrowerImageCeiling(limits.MaxPerRequest, other.MaxPerRequest),
	}
}

// narrowerImageCeiling treats an unpublished ceiling as unbounded.
func narrowerImageCeiling(a, b mo.Option[int32]) mo.Option[int32] {
	if n, ok := a.Get(); ok {
		return mo.Some(min(n, b.OrElse(n)))
	}
	return b
}

// ImageBudget selects the capabilities for ordinary input or steering.
func (s State) ImageBudget(steer bool) ImageLimits {
	caps := s.Controls.Capabilities
	if !steer && s.Status == Starting && caps.Revision == 0 {
		return s.startingImageBudget(caps)
	}
	choice := caps.Effective.OrEmpty()
	if !steer {
		choice = s.Controls.Desired.OrElse(choice)
	}
	return caps.ImageBudget(choice, steer)
}

// startingImageBudget enforces cached image support when known and falls back to unbounded provisional admission.
func (s State) startingImageBudget(caps Capabilities) ImageLimits {
	choice := s.Controls.Desired.OrElse(s.ConfiguredSelection.OrEmpty())
	if choice.Model != "" {
		if limits, ok := caps.Images[choice.Model]; ok {
			return limits
		}
		if caps.ImageKnown && caps.HasModel(choice.Model) {
			return ImageLimits{}
		}
	}
	return ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.None[int32](),
	}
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
	parts, hasUploads, err := resolveImageParts(prior, r.Images)
	if err != nil {
		return nil, err
	}
	// A subset of the original parts needs no upload approval. Dispatch checks the live model.
	if kind == Edit && !hasUploads {
		return parts, nil
	}
	if kind == Native {
		return nil, errors.New("native commands do not accept images")
	}
	return parts, s.ImageBudget(kind == Steer).Check(len(parts))
}

// resolveImageParts limits retained references to the original input being replaced.
func resolveImageParts(prior []Image, inputs []ImageInput) (parts []Image, hasUploads bool, err error) {
	parts = make([]Image, 0, len(inputs))
	for _, input := range inputs {
		part := input.Image
		if input.Data == nil {
			i := slices.IndexFunc(prior, func(v Image) bool { return v.ID == input.ID })
			if i < 0 || slices.Contains(parts, prior[i]) {
				return nil, false, errors.New("invalid or duplicate saved image reference")
			}
			part = prior[i]
		} else {
			hasUploads = true
		}
		parts = append(parts, part)
	}
	return parts, hasUploads, nil
}
