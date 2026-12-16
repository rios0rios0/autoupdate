package entities

// UpdateOptions holds runtime options passed to updaters.
type UpdateOptions struct {
	DryRun       bool
	Verbose      bool
	TargetBranch string
	AutoComplete bool
	// AllowMajorUpdates lets an upgrade cross a major version boundary. Resolved
	// from the settings by MajorUpdatesAllowed, which defaults it to true, so a
	// zero-valued UpdateOptions is the *restrictive* case -- construct it through
	// the run command rather than by hand where the distinction matters.
	AllowMajorUpdates bool
	// PrepareMajorMigrations lets the run prepare a branch for each newer major
	// a dependency published under a different module path, so the notice in the
	// pull request description links to a pull request instead of describing a
	// chore. Resolved by PrepareMajorMigrationsEnabled, which defaults it to
	// true, with the same zero-value caveat as AllowMajorUpdates above.
	PrepareMajorMigrations bool
	// ImageRegistries are the operator's image_registries rules, naming the registry the
	// image pins of a file are pulled from. Only the Terraform updater reads them, for the
	// image pins of Terragrunt files. Resolved by ConfiguredImageRegistries.
	ImageRegistries []ImageRegistryRule
	// ImageMirrors are the operator's image_mirrors rules, naming the registry the image
	// references under a pull-through cache's path prefix are read from. The Terraform updater
	// reads them for the image references of .tf and .hcl files, and the Dockerfile updater for
	// the images of FROM clauses. Resolved by ConfiguredImageMirrors.
	ImageMirrors []ImageMirrorRule
	// ToolingDir is where the scripts an updater runs keep their package managers'
	// caches, downloads and temporary files. A batch run gives each repository its
	// own and removes it with the repository, so nothing a repository needed
	// outlives it. Empty leaves the scripts on the process environment.
	ToolingDir string
	// SharedToolingDir is where a batch run keeps the caches it shares between
	// repositories -- the Go module and build caches -- for as long as the run
	// lasts. Empty keeps them in ToolingDir with everything else.
	SharedToolingDir string
	// PathScope is the part of the repository the pull request being assembled carries, when
	// separate_pull_requests splits the run's upgrades into several. Only an updater implementing
	// repositories.PathScoper reads it, and confines ApplyUpdates to the files it includes. The zero
	// value is the whole repository.
	PathScope PathScope
}
