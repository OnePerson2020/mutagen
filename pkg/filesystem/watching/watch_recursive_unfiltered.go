//go:build !linux || (mutagensspl && mutagenfanotify)

package watching

// NewFilteredRecursiveWatcher creates a new recursive watcher using the
// specified target path. Native recursive watching covers a whole tree at no
// per-directory cost, so the filter is unused on this platform.
func NewFilteredRecursiveWatcher(target string, _ WatchFilter) (RecursiveWatcher, error) {
	return NewRecursiveWatcher(target)
}
