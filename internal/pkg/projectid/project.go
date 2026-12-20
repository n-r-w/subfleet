// Package projectid derives canonical project identities from durable paths.
package projectid

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

const (
	// keyPrefix and keyLength preserve the opaque key format used by Workbench.
	keyPrefix = "p_"
	keyLength = 16
	// gitDirSuffix identifies the common Git directory of a non-bare repository.
	gitDirSuffix = ".git"
	// Kind prefixes keep Git and plain directory scopes distinct.
	gitPrefix = "git:"
	dirPrefix = "dir:"
	// unknownName labels roots without any observed project path.
	unknownName = "Unknown project"
)

// Project identifies a Git, directory, or pathless project.
type Project struct {
	// Name labels the project in navigation.
	Name string
	// Path is the canonical workspace path, if known.
	Path string
	// IsGit denotes a project derived from the Git common directory.
	IsGit bool
}

// Identity derives the display identity from a Git common directory or physical working directory.
func Identity(gitDir, dir string) Project {
	if gitDir != "" {
		path := gitDir
		if filepath.Base(gitDir) == gitDirSuffix {
			path = filepath.Dir(gitDir)
		}
		return Project{
			Name:  filepath.Base(path),
			Path:  path,
			IsGit: true,
		}
	}
	if dir == "" {
		return Project{
			Name:  unknownName,
			Path:  "",
			IsGit: false,
		}
	}
	return Project{
		Name:  filepath.Base(dir),
		Path:  dir,
		IsGit: false,
	}
}

// Key derives the stable opaque identifier from the canonical project scope.
func Key(gitDir, dir string) string {
	raw := dirPrefix + dir
	if gitDir != "" {
		raw = gitPrefix + gitDir
	}
	sum := sha256.Sum256([]byte(raw))
	return keyPrefix + hex.EncodeToString(sum[:])[:keyLength]
}
