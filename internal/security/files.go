// Package security contains security related functions, mainly checking a file
// is within a given path, and symlink handling.
package security

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// IsAppMode reports whether Infracost is running inside a hosted VCS app.
func IsAppMode() bool {
	p := os.Getenv("INFRACOST_CI_PLATFORM")
	return p == "github_app" || p == "gitlab_app"
}

// CheckPathInRepo returns an error in app mode if path resolves outside the
// working directory and any extraParents. It is a no-op outside app mode.
func CheckPathInRepo(path string, extraParents ...string) error {
	if !IsAppMode() {
		return nil
	}

	wd, err := os.Getwd()
	if err != nil {
		return err
	}

	if !IsPathAllowed(path, append([]string{wd}, extraParents...)...) {
		return fmt.Errorf("file %s is not within the repository directory %s", path, wd)
	}

	return nil
}

// IsPathAllowed checks if a path is within any of the supplied parent paths.
// It is the containment security boundary: it resolves symlinks anywhere in
// the path (leaf AND intermediate directory symlinks) before comparing against
// the resolved parents, and returns false if the resolved path escapes every
// supplied parent. An in-repo symlink (e.g. evil -> /etc) therefore cannot be
// used to read files outside the allowed parents via a path like evil/passwd
// whose leaf isn't itself a symlink.
//
// Symlink resolution is cached process-wide via resolveCache so repeated calls
// during a parse session don't repeat the (multiple) syscalls per path.
func IsPathAllowed(path string, allowedParents ...string) bool {
	return isPathAllowed(resolvePathCached, path, allowedParents...)
}

// IsPathAllowedUncached is IsPathAllowed without the resolve cache, for
// callers that write files and so mustn't trust an earlier resolution.
func IsPathAllowedUncached(path string, allowedParents ...string) bool {
	return isPathAllowed(resolvePath, path, allowedParents...)
}

func isPathAllowed(resolve func(string) string, path string, allowedParents ...string) bool {
	if path == "" {
		path = "."
	}

	pathAbs, err := absNoClean(path)
	if err != nil {
		return false
	}

	pathResolved := resolve(pathAbs)
	if pathResolved == "" {
		return false
	}

	for _, parent := range allowedParents {
		if parent == "" {
			continue
		}
		parentAbs, err := absNoClean(parent)
		if err != nil {
			continue
		}
		parentResolved := resolve(parentAbs)
		if parentResolved == "" {
			continue
		}

		if strings.HasPrefix(pathResolved+string(filepath.Separator), parentResolved+string(filepath.Separator)) {
			return true
		}
	}

	return false
}

// absNoClean is filepath.Abs without the lexical clean, which would drop a
// "link/.." pair before the symlink is resolved.
func absNoClean(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return wd + string(filepath.Separator) + path, nil
}

// resolveCache memoises symlink resolution keyed by absolute, uncleaned input
// path. Filesystem state changes during a parse session would invalidate the
// cache, but parser usage doesn't mutate the paths it's inspecting — sources
// are read-only during evaluation.
var resolveCache sync.Map

func resolvePathCached(pathAbs string) string {
	if v, ok := resolveCache.Load(pathAbs); ok {
		return v.(string)
	}
	resolved := resolvePath(pathAbs)
	resolveCache.Store(pathAbs, resolved)
	return resolved
}

// resolvePath returns "" when the path can't be resolved, which callers treat
// as not allowed.
func resolvePath(pathAbs string) string {
	resolved, err := RecursivelyResolveSymlink(pathAbs)
	if err != nil {
		return ""
	}
	return filepath.Clean(resolved)
}

// RecursivelyResolveSymlink resolves symlinks anywhere in an absolute path,
// walking it one component at a time so that ".." applies to the resolved
// parent, as the OS does, rather than being cleaned away first. Dangling
// symlinks are followed too, since a write through one creates its target.
// Components that don't exist yet are appended as-is.
func RecursivelyResolveSymlink(path string) (string, error) {
	return resolveSymlinks(path, 0)
}

const maxSymlinkDepth = 40

func resolveSymlinks(path string, depth int) (string, error) {
	if depth > maxSymlinkDepth {
		return "", errors.New("too many levels of symbolic links")
	}

	vol := filepath.VolumeName(path)
	resolved := vol + string(filepath.Separator)
	for _, part := range strings.Split(path[len(vol):], string(filepath.Separator)) {
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		resolved = filepath.Join(resolved, part)

		info, err := os.Lstat(resolved)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && info.Mode()&os.ModeSymlink == 0) {
			continue
		}
		if err != nil {
			return "", err
		}

		target, err := os.Readlink(resolved)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Dir(resolved) + string(filepath.Separator) + target
		}
		if resolved, err = resolveSymlinks(target, depth+1); err != nil {
			return "", err
		}
	}
	return resolved, nil
}

// IsSymlink returns true if the path's leaf is a symlink.
func IsSymlink(path string) bool {
	fileInfo, err := os.Lstat(path)
	return err == nil && fileInfo.Mode()&os.ModeSymlink == os.ModeSymlink
}
