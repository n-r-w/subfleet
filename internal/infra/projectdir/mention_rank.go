package projectdir

import (
	"cmp"
	"strings"
)

// mentionScore holds the sort key for ranking a file or directory mention candidate.
type mentionScore struct {
	tier    int    // tier is the primary match-quality rank (lower is better).
	primary int    // primary breaks ties within a tier by offset, distance, or negative fuzzy score.
	depth   int    // depth is the number of path separators in the candidate.
	length  int    // length is the candidate path length excluding a trailing slash.
	path    string // path is the original candidate path used for final lexical tie-breaking.
}

// scoreMention computes the ranking score for path against query, returning false when unmatched.
func scoreMention(path, query string) (mentionScore, bool) {
	q := strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(query)), "\\", "/"), "./")
	isDir := strings.HasSuffix(path, "/")
	trimmed := strings.TrimSuffix(path, "/")
	lower := strings.ToLower(trimmed)
	depth := strings.Count(trimmed, "/")
	if q == "" {
		return mentionScore{
			tier:    0,
			primary: 0,
			depth:   depth,
			length:  len(trimmed),
			path:    path,
		}, true
	}
	var tier, primary int
	var matched bool
	if strings.Contains(q, "/") {
		tier, primary, matched = scorePathQuery(lower, trimmed, strings.TrimSuffix(q, "/"))
	} else {
		tier, primary, matched = scoreNameQuery(lower, trimmed, q, isDir)
	}
	if !matched {
		return mentionScore{}, false
	}
	return mentionScore{
		tier:    tier,
		primary: primary,
		depth:   depth,
		length:  len(trimmed),
		path:    path,
	}, true
}

// scorePathQuery ranks a query containing a path separator against a candidate path.
func scorePathQuery(lower, orig, q string) (tier, primary int, ok bool) {
	const (
		tierExact = iota
		tierSuffix
		tierPrefix
		tierSegSub
		tierSub
		tierFuzzy
	)
	switch {
	case lower == q:
		return tierExact, 0, true
	case strings.HasSuffix(lower, "/"+q):
		return tierSuffix, 0, true
	case strings.HasPrefix(lower, q):
		return tierPrefix, 0, true
	}
	if idx := strings.Index(lower, "/"+q); idx >= 0 {
		return tierSegSub, idx, true
	}
	if idx := strings.Index(lower, q); idx >= 0 {
		return tierSub, idx, true
	}
	if score, matched := fuzzyMatchScore(lower, orig, q); matched {
		return tierFuzzy, -score, true
	}
	return 0, 0, false
}

// scoreNameQuery ranks a single-segment query against basename, stem, parent segments, and fuzzy matches.
func scoreNameQuery(lower, orig, q string, isDir bool) (tier, primary int, ok bool) {
	const (
		tierExactBase = iota
		tierExactStem
		tierPrefixBase
		tierWordBase
		tierSubBase
		tierSegParent
		tierSubPath
		tierFuzzyBase
		tierFuzzyPath
	)
	slash := strings.LastIndexByte(orig, '/')
	origBase := orig[slash+1:]
	base := lower[slash+1:]
	stem := base
	if !isDir {
		if dot := strings.LastIndexByte(base, '.'); dot > 0 {
			stem = base[:dot]
		}
	}
	switch {
	case base == q:
		return tierExactBase, 0, true
	case !isDir && stem == q:
		return tierExactStem, 0, true
	case strings.HasPrefix(base, q):
		return tierPrefixBase, 0, true
	}
	if offset, matched := wordBoundaryMatch(origBase, base, q); matched {
		return tierWordBase, offset, true
	}
	if idx := strings.Index(base, q); idx >= 0 {
		return tierSubBase, idx, true
	}
	if dist, matched := segmentMatchDistance(lower, q); matched {
		return tierSegParent, dist, true
	}
	if idx := strings.Index(lower, q); idx >= 0 {
		return tierSubPath, idx, true
	}
	const minFuzzyLen = 2
	if len(q) >= minFuzzyLen {
		if score, matched := fuzzyMatchScore(base, origBase, q); matched {
			return tierFuzzyBase, -score, true
		}
		if score, matched := fuzzyMatchScore(lower, orig, q); matched {
			return tierFuzzyPath, -score, true
		}
	}
	return 0, 0, false
}

// compareMention orders two mention scores from best match to worst.
func compareMention(a, b mentionScore) int {
	return cmp.Or(
		cmp.Compare(a.tier, b.tier),
		cmp.Compare(a.primary, b.primary),
		cmp.Compare(a.depth, b.depth),
		cmp.Compare(a.length, b.length),
		strings.Compare(a.path, b.path),
	)
}

// wordBoundaryMatch finds the first occurrence of q in lower aligned to a word boundary in orig.
func wordBoundaryMatch(orig, lower, q string) (int, bool) {
	offset := 0
	for {
		idx := strings.Index(lower[offset:], q)
		if idx < 0 {
			return 0, false
		}
		pos := offset + idx
		if isWordBoundary(orig, pos) {
			return pos, true
		}
		offset = pos + 1
	}
}

// segmentMatchDistance returns the distance from the nearest matching parent segment to the basename.
func segmentMatchDistance(lower, q string) (int, bool) {
	parts := strings.Split(lower, "/")
	const lastParentOffset = 2
	for i := len(parts) - lastParentOffset; i >= 0; i-- {
		if parts[i] == q {
			return len(parts) - lastParentOffset - i, true
		}
	}
	return 0, false
}

// isWordBoundary reports whether pos starts a token or camelCase word in orig.
func isWordBoundary(orig string, pos int) bool {
	if pos == 0 {
		return true
	}
	prev, cur := orig[pos-1], orig[pos]
	if prev == '/' || prev == '-' || prev == '_' || prev == '.' || prev == ' ' {
		return true
	}
	return cur >= 'A' && cur <= 'Z' && (prev < 'A' || prev > 'Z')
}

// fuzzyMatchScore scores a subsequence match of query in lower using boundary and gap weights.
func fuzzyMatchScore(lower, orig, query string) (int, bool) {
	const (
		scoreMatch       = 1
		bonusConsecutive = 6
		bonusBoundary    = 8
		bonusFirst       = 10
		penaltyGapStart  = 3
		penaltyGapExtend = 1
	)
	if query == "" {
		return 0, true
	}
	if len(query) > len(lower) {
		return 0, false
	}
	const noPrevMatch = -2
	score, qi, prevMatch, inGap := 0, 0, noPrevMatch, false
	for i := 0; i < len(lower) && qi < len(query); i++ {
		if lower[i] != query[qi] {
			if prevMatch >= 0 {
				if inGap {
					score -= penaltyGapExtend
				} else {
					score -= penaltyGapStart
					inGap = true
				}
			}
			continue
		}
		score += scoreMatch
		switch {
		case i == 0:
			score += bonusFirst
		case i == prevMatch+1:
			score += bonusConsecutive
		case isWordBoundary(orig, i):
			score += bonusBoundary
		}
		prevMatch, inGap = i, false
		qi++
	}
	if qi != len(query) {
		return 0, false
	}
	return score, true
}
