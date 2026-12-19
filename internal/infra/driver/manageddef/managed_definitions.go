// Package manageddef manages content-hashed agent definition files materialized for backend drivers.
package manageddef

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/samber/mo"
)

// privateDirectory restricts newly created managed-definition directories to the current user.
const privateDirectory os.FileMode = 0o700

// unsafeRole replaces characters that cannot be used in a managed definition filename.
var unsafeRole = regexp.MustCompile(`[^a-z0-9-]+`)

// managedSuffix matches the sanitized role stem and 8-hex-char content hash suffix.
var managedSuffix = regexp.MustCompile(`^[a-z0-9-]+-[a-f0-9]{8}$`)

// ManagedDefinition is the immutable file content, extension, and generated name for one role.
type ManagedDefinition struct {
	// Name is the deterministic filename stem without its extension.
	Name string `json:"name"`
	// Extension is the validated filename suffix including its leading dot.
	Extension string `json:"extension"`
	// Dir is the absolute directory where the definition file resides.
	Dir string `json:"dir"`
	// Content is the exact file body materialized at Path.
	Content string `json:"content"`
}

// ValidDefinitionExtension checks that a definition suffix is a safe local filename suffix.
func ValidDefinitionExtension(ext string) bool {
	if ext == "" || ext == "." || ext == ".." {
		return false
	}
	if strings.ContainsAny(ext, "/\\\x00") || strings.Contains(ext, "..") {
		return false
	}
	return true
}

// safeRoleStem converts a role name into a lowercase ASCII filename stem.
func safeRoleStem(role string) string {
	stem := strings.Trim(unsafeRole.ReplaceAllString(strings.ToLower(role), "-"), "-")
	if stem == "" {
		return "agent"
	}
	return stem
}

// ManagedDefinitionName builds a deterministic managed definition filename stem for prefix and role.
func ManagedDefinitionName(prefix, role string, unsignedContent []byte) string {
	hash := sha256.Sum256(unsignedContent)
	const nameFormat = "%s%s-%x"
	return fmt.Sprintf(nameFormat, prefix, safeRoleStem(role), hash[:4])
}

// isManagedDefinitionName reports whether name matches <prefix><stem>-<8hex>.
func isManagedDefinitionName(prefix, name string) bool {
	if prefix == "" || !strings.HasPrefix(name, prefix) {
		return false
	}
	return managedSuffix.MatchString(strings.TrimPrefix(name, prefix))
}

// DecodeManagedDefinition validates path components before using a saved managed definition.
func DecodeManagedDefinition(prefix, data string) (ManagedDefinition, error) {
	var d ManagedDefinition
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		return ManagedDefinition{}, fmt.Errorf("decode saved managed definition: %w", err)
	}
	if !isManagedDefinitionName(prefix, d.Name) || !ValidDefinitionExtension(d.Extension) || !filepath.IsAbs(d.Dir) {
		return ManagedDefinition{}, fmt.Errorf(
			"saved launch has an invalid managed definition %q in %q",
			d.Name,
			d.Dir,
		)
	}
	return d, nil
}

// Path returns the full filesystem path for this managed definition.
func (d ManagedDefinition) Path() string {
	return filepath.Join(d.Dir, d.Name+d.Extension)
}

// Materialize installs a complete definition atomically and returns its file identity only if it created the target.
func (d ManagedDefinition) Materialize() (_ mo.Option[os.FileInfo], err error) {
	notCreated := mo.None[os.FileInfo]()
	if d.Name == "" {
		return notCreated, nil
	}
	if mkdirErr := os.MkdirAll(d.Dir, privateDirectory); mkdirErr != nil {
		return notCreated, fmt.Errorf("prepare managed definitions: %w", mkdirErr)
	}
	path := d.Path()
	if matchErr := d.checkExisting(path); !errors.Is(matchErr, os.ErrNotExist) {
		return notCreated, matchErr
	}
	file, err := os.CreateTemp(d.Dir, "."+d.Name+"-*")
	if err != nil {
		return notCreated, fmt.Errorf("create managed definition: %w", err)
	}
	defer func() { err = errors.Join(err, os.Remove(file.Name())) }()
	_, writeErr := file.WriteString(d.Content)
	info, statErr := file.Stat()
	if fileErr := errors.Join(writeErr, statErr, file.Close()); fileErr != nil {
		return notCreated, fmt.Errorf("write managed definition: %w", fileErr)
	}
	// Publish the completed file without replacing an occupied pathname.
	if linkErr := os.Link(file.Name(), path); linkErr != nil {
		if errors.Is(linkErr, os.ErrExist) {
			return notCreated, d.checkExisting(path)
		}
		return notCreated, linkErr
	}
	return mo.Some(info), nil
}

// checkExisting permits reuse of a definition only if it is a regular file with identical content.
func (d ManagedDefinition) checkExisting(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("managed definition %q is not a regular file", path)
	}
	data, err := os.ReadFile(path) //nolint:gosec // The driver generates the filename in the configured directory.
	if err != nil {
		return err
	}
	if string(data) != d.Content {
		return fmt.Errorf("managed definition %q has different content", path)
	}
	return nil
}

// installedDefinition proves the daemon installed this file with exactly these bytes.
type installedDefinition struct {
	// file records the inode, size, and mtime returned when the daemon created the file.
	file os.FileInfo
	// digest is the SHA-256 hash of the materialized content.
	digest [sha256.Size]byte
}

// ManagedDefinitionStore tracks exclusively created managed definitions for safe pruning.
type ManagedDefinitionStore struct {
	// mu guards installed across concurrent Record, Empty, and Prune calls.
	mu sync.Mutex
	// installed maps canonicalized file paths to daemon-created file identities and digests.
	installed map[string]installedDefinition
}

// NewManagedDefinitionStore constructs an empty store for tracking daemon-installed managed definitions.
func NewManagedDefinitionStore() *ManagedDefinitionStore {
	return &ManagedDefinitionStore{
		mu:        sync.Mutex{},
		installed: make(map[string]installedDefinition),
	}
}

// Empty reports whether the store currently tracks zero daemon-installed definitions.
func (s *ManagedDefinitionStore) Empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.installed) == 0
}

// Record registers a newly created managed definition file and its content digest for future pruning.
func (s *ManagedDefinitionStore) Record(d ManagedDefinition, info os.FileInfo) {
	path := d.Path()
	if physical, resolveErr := filepath.EvalSymlinks(d.Dir); resolveErr == nil {
		path = filepath.Join(physical, filepath.Base(path))
	}
	entry := installedDefinition{
		file:   info,
		digest: sha256.Sum256([]byte(d.Content)),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installed[path] = entry
}

// Prune removes only unchanged files installed by this daemon that are no longer in referencedPaths.
func (s *ManagedDefinitionStore) Prune(ctx context.Context, referencedPaths map[string]struct{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.installed) == 0 {
		return nil
	}
	keep, err := resolveReferences(ctx, referencedPaths)
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, path := range slices.Sorted(maps.Keys(s.installed)) {
		if contextErr := ctx.Err(); contextErr != nil {
			return errors.Join(cleanupErr, contextErr)
		}
		done, pruneErr := s.installed[path].prune(path, keep)
		cleanupErr = errors.Join(cleanupErr, pruneErr)
		if done {
			delete(s.installed, path)
		}
	}
	return cleanupErr
}

// resolveReferences compares file identity, not case or spelling of directory paths.
func resolveReferences(ctx context.Context, paths map[string]struct{}) ([]os.FileInfo, error) {
	files := make([]os.FileInfo, 0, len(paths))
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("inspect retained managed target %q: %w", path, err)
		default:
			files = append(files, info)
		}
	}
	return files, nil
}

// prune forgets replaced or edited files and retries genuine cleanup failures on a later reload.
func (d installedDefinition) prune(path string, keep []os.FileInfo) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // A previously known directory can be temporarily unavailable.
	}
	if err != nil {
		return false, fmt.Errorf("inspect installed managed definition %q: %w", path, err)
	}
	if !d.matches(info) {
		return true, nil
	}
	if slices.ContainsFunc(keep, func(ref os.FileInfo) bool { return os.SameFile(info, ref) }) {
		return false, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // This path was exclusively installed by this daemon.
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read installed managed definition %q: %w", path, err)
	}
	if sha256.Sum256(data) != d.digest {
		return true, nil
	}
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("recheck installed managed definition %q: %w", path, err)
	}
	if !d.matches(current) {
		return true, nil
	}
	if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return false, fmt.Errorf("prune managed definition: %w", removeErr)
	}
	return true, nil
}

// matches rejects a replaced file or a changed revision before content comparison.
func (d installedDefinition) matches(info os.FileInfo) bool {
	return info.Mode().IsRegular() && os.SameFile(d.file, info) &&
		d.file.Size() == info.Size() && d.file.ModTime().Equal(info.ModTime())
}
