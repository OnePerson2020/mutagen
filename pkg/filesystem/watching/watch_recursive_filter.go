package watching

import (
	"os"
	"path/filepath"
	"strings"
)

// skipped reports whether filter skips a target-relative event path, deciding
// each directory above it in turn as a filtered watcher decides them on the way
// down. A leaf that's no longer there can't say whether it was a directory, so
// it's only skipped if it would be either way.
func skipped(target, path string, filter WatchFilter) bool {
	if path == "" {
		return false
	}
	masked := false
	components := strings.Split(path, "/")
	for i := range components[:len(components)-1] {
		skip, childMasked := filter(strings.Join(components[:i+1], "/"), true, masked)
		if skip {
			return true
		}
		masked = childMasked
	}
	if info, err := os.Lstat(filepath.Join(target, path)); err == nil {
		skip, _ := filter(path, info.IsDir(), masked)
		return skip
	}
	skipFile, _ := filter(path, false, masked)
	skipDirectory, _ := filter(path, true, masked)
	return skipFile && skipDirectory
}
