package watching

// RecursiveWatcher is the interface implemented by recursive filesystem
// watching implementations. It is not safe for concurrent usage, though the
// channels returned by its methods may (and should) be polled simultaneously.
type RecursiveWatcher interface {
	// Events returns a channel that provides the paths of event notifications.
	Events() <-chan string
	// Errors returns a channel that is populated if a watch error occurs. If an
	// error occurs, then the watcher should be terminated. If Terminate is
	// invoked before any other error occurs, then it will be populated by
	// ErrWatchTerminated.
	Errors() <-chan error
	// Terminate terminates all watching operations and releases any resources
	// associated with the watcher.
	Terminate() error
}

// WatchFilter decides what a filtered recursive watcher leaves alone. It
// receives a target-relative path, whether or not that path is a directory, and
// whether or not the parent directory's contents are masked (as the filter
// reported for the parent; false for the target itself). It reports whether to
// skip the path (for a directory, neither it nor anything beneath it is
// watched; for other content, its events aren't reported) and whether the
// path's own contents are masked.
type WatchFilter func(path string, directory, parentMasked bool) (skip, masked bool)
