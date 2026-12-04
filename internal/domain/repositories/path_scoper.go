package repositories

// PathScoper is an optional interface for a LocalUpdater whose ApplyUpdates confines itself to the
// files UpdateOptions.PathScope includes: it reads, plans and rewrites only those, so the changelog
// entries it writes describe only them too.
//
// separate_pull_requests needs it. A batch run sends the upgrades to some of a repository's files to
// a pull request of their own, and runs every PathScoper once for each pull request, each time with
// the scope of that pull request. Only an updater that finds the files it rewrites by walking the tree
// can be told which of them to leave alone; a package manager upgrades a whole project at a time -- a
// manifest and the lockfile resolved from it -- so the updaters driving one do not implement this, and
// run once, for the repository's main pull request, with the whole repository in reach.
type PathScoper interface {
	// HonoursPathScope reports whether ApplyUpdates confines itself to UpdateOptions.PathScope.
	HonoursPathScope() bool
}
