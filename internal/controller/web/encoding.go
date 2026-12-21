package web

import (
	"cmp"
	"slices"
	"strings"
)

// Header names and coding tokens used for static asset negotiation.
const (
	acceptEncodingHeader  = "Accept-Encoding"
	contentEncodingHeader = "Content-Encoding"
	contentLengthHeader   = "Content-Length"
	rangeHeader           = "Range"
	brotliCoding          = "br"
	gzipCoding            = "gzip"
	identityCoding        = "identity"
	wildcardCoding        = "*"
	qualityParameter      = "q="
	brotliSuffix          = ".br"
	gzipSuffix            = ".gz"
	maxQuality            = 1000
)

// assetCoding pairs a representation name with its build output suffix.
type assetCoding struct {
	// name is the HTTP coding token.
	name string
	// suffix locates the representation relative to the original asset.
	suffix string
}

// assetPreferences stores explicit coding weights in thousandths.
type assetPreferences map[string]int

// parseAssetPreferences combines explicit preferences across every field line.
func parseAssetPreferences(lines []string) assetPreferences {
	prefs := make(assetPreferences)
	for _, line := range lines {
		for item := range strings.SplitSeq(line, ",") {
			token, param, hasParam := strings.Cut(strings.ToLower(item), ";")
			token = strings.TrimSpace(token)
			switch token {
			case brotliCoding, gzipCoding, identityCoding, wildcardCoding:
			default:
				continue
			}
			weight := maxQuality
			if hasParam {
				var ok bool
				weight, ok = parseQuality(strings.TrimSpace(param))
				if !ok {
					continue
				}
			}
			// An explicit exclusion cannot be undone by a duplicate list entry.
			if prior, ok := prefs[token]; ok {
				weight = min(weight, prior)
			}
			prefs[token] = weight
		}
	}
	return prefs
}

// quality returns the effective preference for this coding, with zero meaning unacceptable.
func (p assetPreferences) quality(coding string) int {
	if weight, ok := p[coding]; ok {
		return weight
	}
	wildcard, ok := p[wildcardCoding]
	if coding == identityCoding && (!ok || wildcard > 0) {
		// The implicit fallback ties only the least positive explicit weight and loses that tie.
		return 1
	}
	return wildcard
}

// rankedCodings orders representations by quality, preserving the server's tie preference.
func (p assetPreferences) rankedCodings() [3]assetCoding {
	codings := [...]assetCoding{
		{name: brotliCoding, suffix: brotliSuffix},
		{name: gzipCoding, suffix: gzipSuffix},
		{name: identityCoding, suffix: ""},
	}
	slices.SortStableFunc(
		codings[:],
		func(a, b assetCoding) int { return cmp.Compare(p.quality(b.name), p.quality(a.name)) },
	)
	return codings
}

// parseQuality accepts an RFC 9110 weight parameter, rejecting malformed or out-of-range values.
func parseQuality(param string) (int, bool) {
	value, ok := strings.CutPrefix(param, qualityParameter)
	if !ok || value == "" || (value[0] != '0' && value[0] != '1') {
		return 0, false
	}
	whole := int(value[0]-'0') * maxQuality
	if len(value) == 1 {
		return whole, true
	}
	if value[1] != '.' || len(value) > 5 {
		return 0, false
	}
	weight := whole
	scale := maxQuality
	for _, digit := range value[2:] {
		if digit < '0' || digit > '9' {
			return 0, false
		}
		scale /= 10
		weight += int(digit-'0') * scale
	}
	return weight, weight <= maxQuality
}
