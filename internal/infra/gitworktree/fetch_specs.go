package gitworktree

import (
	"context"
	"slices"
	"strings"
)

// Fetch configuration selectors use Git's effective configuration, including includes.
const (
	configNull      = "--null"
	configGetRegexp = "--get-regexp"
	fetchSpecKeys   = `^remote\..*\.fetch$`
	remoteKeyPrefix = "remote."
	fetchKeySuffix  = ".fetch"
)

// readFetchSpecs collects configured fetch mappings independently of the ref namespace.
func readFetchSpecs(ctx context.Context, root string, remotes []string) (map[string][]string, error) {
	specs := make(map[string][]string, len(remotes))
	if len(remotes) == 0 {
		return specs, nil
	}
	out, err := gitAt(ctx, localTimeout, root, configCommand, configNull, configGetRegexp, fetchSpecKeys)
	if gitExit(err, 1) {
		return specs, nil
	}
	if err != nil {
		return nil, err
	}
	for record := range strings.SplitSeq(out, "\x00") {
		key, value, ok := strings.Cut(record, "\n")
		name := strings.TrimSuffix(strings.TrimPrefix(key, remoteKeyPrefix), fetchKeySuffix)
		if ok && slices.Contains(remotes, name) {
			specs[name] = append(specs[name], value)
		}
	}
	return specs, nil
}

// matchFetchSource finds an unambiguous remote and source branch for a destination ref.
func matchFetchSource(ref string, specs map[string][]string) (remote, branch string) {
	var source string
	for name, mappings := range specs {
		for _, mapping := range mappings {
			candidate, ok := reverseFetchMapping(ref, mapping)
			if !ok || excludedFetchSource(candidate, mappings) {
				continue
			}
			if remote != "" && (remote != name || source != candidate) {
				return "", ""
			}
			remote, source = name, candidate
		}
	}
	branch, _ = strings.CutPrefix(source, localRefPrefix)
	if branch == source {
		branch = ""
	}
	return remote, branch
}

// reverseFetchMapping applies an exact or single-wildcard destination to recover its source.
func reverseFetchMapping(ref, mapping string) (string, bool) {
	if strings.HasPrefix(mapping, "^") {
		return "", false
	}
	source, destination, ok := strings.Cut(strings.TrimPrefix(mapping, "+"), ":")
	if !ok || source == "" {
		return "", false
	}
	match, ok := matchRefPattern(ref, destination)
	if !ok {
		return "", false
	}
	return strings.Replace(source, "*", match, 1), true
}

// excludedFetchSource applies the remote's negative refspecs after positive mapping.
func excludedFetchSource(source string, mappings []string) bool {
	for _, mapping := range mappings {
		if pattern, negative := strings.CutPrefix(mapping, "^"); negative {
			if _, ok := matchRefPattern(source, pattern); ok {
				return true
			}
		}
	}
	return false
}

// matchRefPattern extracts the wildcard segment of a Git fetch refspec, if one is present.
func matchRefPattern(ref, pattern string) (string, bool) {
	prefix, suffix, wildcard := strings.Cut(pattern, "*")
	if !wildcard {
		return "", ref == pattern
	}
	rest, ok := strings.CutPrefix(ref, prefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(rest, suffix)
}
