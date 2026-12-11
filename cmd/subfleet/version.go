package main

import (
	"runtime/debug"
	"strings"

	"golang.org/x/mod/module"
)

const (
	// devVersionPrefix prefixes abbreviated commit hashes on untagged builds.
	devVersionPrefix = "dev-"

	// fallbackVersion identifies a build when neither ldflags nor VCS metadata are available.
	fallbackVersion = "dev"

	// develModuleVersion is the placeholder Go writes to Main.Version for local builds.
	develModuleVersion = "(devel)"

	// dirtyVersionSuffix is appended by Go to Main.Version when the working tree has changes.
	dirtyVersionSuffix = "+dirty"

	// vcsRevisionKey is the Go build setting carrying the VCS commit hash.
	vcsRevisionKey = "vcs.revision"

	// shortCommitLength matches Git's default abbreviated commit hash width.
	shortCommitLength = 7
)

// resolveVersion determines the build version from an injected value or Go build metadata.
func resolveVersion(injected string, info *debug.BuildInfo) string {
	if trimmed := strings.TrimSpace(injected); trimmed != "" {
		return trimmed
	}
	if info == nil {
		return fallbackVersion
	}
	cleanModule := strings.TrimSuffix(strings.TrimSpace(info.Main.Version), dirtyVersionSuffix)
	if cleanModule != "" && cleanModule != develModuleVersion && !module.IsPseudoVersion(cleanModule) {
		return cleanModule
	}
	if rev := vcsRevision(info.Settings); rev != "" {
		return formatDevVersion(rev)
	}
	if rev, err := module.PseudoVersionRev(cleanModule); err == nil && rev != "" {
		return formatDevVersion(rev)
	}
	return fallbackVersion
}

// vcsRevision returns the VCS commit hash recorded in Go build settings, if present.
func vcsRevision(settings []debug.BuildSetting) string {
	for _, setting := range settings {
		if setting.Key == vcsRevisionKey {
			return strings.TrimSpace(setting.Value)
		}
	}
	return ""
}

// formatDevVersion formats a commit hash as dev-<short-hash>.
func formatDevVersion(revision string) string {
	if len(revision) > shortCommitLength {
		revision = revision[:shortCommitLength]
	}
	return devVersionPrefix + revision
}

// currentVersion resolves the version of the running subfleet binary.
func currentVersion() string {
	info, _ := debug.ReadBuildInfo()
	return resolveVersion(version, info)
}
