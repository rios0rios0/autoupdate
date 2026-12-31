package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	logger "github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	infraRepos "github.com/rios0rios0/autoupdate/internal/infrastructure/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/gitlocal"
	"github.com/rios0rios0/autoupdate/internal/support"
	gitops "github.com/rios0rios0/gitforge/v4/pkg/git/infrastructure"
)

// defaultRepoConcurrency is the number of repositories processed in parallel
// within an organization when neither the config file nor the CLI overrides it.
// Repository processing is I/O-bound (clone + remote API calls), so a small
// fan-out yields a near-linear speedup without overwhelming provider rate
// limits or local disk. Set concurrency to 1 to restore sequential processing.
const defaultRepoConcurrency = 4

// ErrRunFailed is returned by RunCommand.Execute when something failed: a repository it could
// not update, or an organization or a provider it could not reach. A failure never stops the
// run; it is returned once every repository has been processed, so the process exits non-zero.
var ErrRunFailed = errors.New("the run failed")

// Run is the interface for the run command (batch mode).
type Run interface {
	Execute(ctx context.Context, settings *entities.Settings, opts RunOptions) error
}

// RunOptions holds runtime options for a single run.
type RunOptions struct {
	DryRun       bool
	Verbose      bool
	ProviderName string // If set, only process this provider (CLI override)
	OrgOverride  string // If set, only process this org (CLI override)
	UpdaterName  string // If set, only run this updater (CLI override)
	Concurrency  int    // If > 0, process this many repos in parallel (CLI override)
	// Shard, when set, keeps only this shard of each organization's repositories, so a run can
	// be split across parallel CI jobs. Set only from the command line; the zero value is the
	// whole run.
	Shard entities.Shard
}

// RunCommand orchestrates the full dependency update flow:
// discover repositories -> detect ecosystems -> create update PRs.
type RunCommand struct {
	providerRegistry *infraRepos.ProviderRegistry
	updaterRegistry  *infraRepos.UpdaterRegistry
}

// NewRunCommand creates a new RunCommand with the given registries.
func NewRunCommand(
	providerRegistry *infraRepos.ProviderRegistry,
	updaterRegistry *infraRepos.UpdaterRegistry,
) *RunCommand {
	return &RunCommand{
		providerRegistry: providerRegistry,
		updaterRegistry:  updaterRegistry,
	}
}

// Execute runs the full update cycle using the provided configuration. It returns ErrRunFailed
// when anything failed, after listing every failure.
func (it *RunCommand) Execute(
	ctx context.Context,
	settings *entities.Settings,
	runOpts RunOptions,
) error {
	if runOpts.Verbose {
		logger.SetLevel(logger.DebugLevel)
	}

	gitlocal.CleanupStaleTempDirs()

	cache := newRunSharedCache()
	defer removeRunSharedCache(cache)

	totalPRs := 0
	totalRepos := 0
	var failures []error

	for _, provCfg := range settings.Providers {
		if runOpts.ProviderName != "" && provCfg.Type != runOpts.ProviderName {
			continue
		}

		prs, repos, errs := it.processProvider(ctx, provCfg, settings, runOpts, cache)
		totalPRs += prs
		totalRepos += repos
		failures = append(failures, errs...)
	}

	logger.Infof(
		"Run complete: %d repos processed, %d PRs created, %d errors",
		totalRepos, totalPRs, len(failures),
	)
	return reportRunFailures(failures)
}

// reportRunFailures lists the run's failures at its end, each naming the repository it happened
// in (or the organization or provider, when the run never reached a repository), and returns
// ErrRunFailed when there is any. Each one was logged when it happened too, but in the middle of a
// long log; this is the list someone reads when the job is red.
func reportRunFailures(failures []error) error {
	if len(failures) == 0 {
		return nil
	}

	logger.Error("Failures in this run:")
	for _, failure := range failures {
		logger.Errorf("  %v", failure)
	}
	return fmt.Errorf("%w with %d error(s)", ErrRunFailed, len(failures))
}

// newRunSharedCache creates the cache the run shares between its repositories (see
// support.SharedCache). A run that cannot create one -- or cannot read how much disk
// is left to keep it bounded -- runs without it, which keeps every cache in each
// repository's workspace: slower, and just as correct.
func newRunSharedCache() *support.SharedCache {
	cache, err := support.NewSharedCache()
	if err != nil {
		logger.Warnf("[autoupdate] Not sharing the Go caches between repositories: %v", err)
		return nil
	}
	logger.Debugf("[autoupdate] Sharing the Go caches between repositories in %s", cache.Dir())
	return cache
}

// removeRunSharedCache deletes the shared cache once the run is done, and says so
// when it cannot, for the reason removeRepositoryWorkspace does.
func removeRunSharedCache(cache *support.SharedCache) {
	if err := cache.Remove(); err != nil {
		logger.Warnf("[autoupdate] Could not remove the shared cache %s: %v", cache.Dir(), err)
	}
}

// processProvider initializes a single provider and processes all its organizations. It returns
// the pull requests it opened, the repositories it processed, and its failures.
func (it *RunCommand) processProvider(
	ctx context.Context,
	provCfg entities.ProviderConfig,
	settings *entities.Settings,
	runOpts RunOptions,
	cache *support.SharedCache,
) (int, int, []error) {
	provider, err := it.providerRegistry.Get(provCfg.Type, provCfg.Token)
	if err != nil {
		logger.Errorf("Failed to initialize provider %q: %v", provCfg.Type, err)
		return 0, 0, []error{fmt.Errorf("failed to initialize provider %q: %w", provCfg.Type, err)}
	}

	logger.Infof("Processing provider: %s", provider.Name())

	totalPRs, totalRepos := 0, 0
	var failures []error
	for _, org := range provCfg.Organizations {
		if runOpts.OrgOverride != "" && org != runOpts.OrgOverride {
			continue
		}

		prs, repos, errs := it.processOrganization(ctx, provider, org, settings, runOpts, cache)
		totalPRs += prs
		totalRepos += repos
		failures = append(failures, errs...)
	}

	return totalPRs, totalRepos, failures
}

// processOrganization discovers repositories in an organization and processes each one. It
// returns the pull requests it opened, the repositories it processed, and its failures, each
// named after the repository it happened in.
func (it *RunCommand) processOrganization(
	ctx context.Context,
	provider repositories.ProviderRepository,
	org string,
	settings *entities.Settings,
	runOpts RunOptions,
	cache *support.SharedCache,
) (int, int, []error) {
	logger.Infof("Discovering repositories in %q...", org)

	repos, discoverErr := provider.DiscoverRepositories(ctx, org)
	if discoverErr != nil {
		logger.Errorf("Failed to discover repos in %q: %v", org, discoverErr)
		return 0, 0, []error{fmt.Errorf("failed to discover repos in %q: %w", org, discoverErr)}
	}

	repos = filterRepositories(repos, settings)
	found := len(repos)
	// A split run keeps its own slice of what the exclusions left, so every job deals out the
	// same list; the counts this returns, and the run's summary with them, are the shard's own.
	repos = runOpts.Shard.Select(repos)
	concurrency := resolveConcurrency(settings, runOpts)
	logRepositoriesFound(org, found, len(repos), runOpts.Shard, concurrency)

	// Repository processing is independent and I/O-bound (clone + remote API
	// calls), so repos are processed concurrently with a bounded worker pool.
	// Each repo clones into its own temp directory, the shared provider/updater
	// instances are stateless, and the aggregate accumulators are guarded by a
	// mutex, so the fan-out is safe. Per-repo failures are collected (not
	// returned to the group) to preserve the "continue on error" behavior: one
	// repository failing never stops the others, so the goroutines never return
	// an error and Wait cannot fail. Execute reports them once every repository
	// has been processed.
	var (
		mu       sync.Mutex
		totalPRs int
		failures []error
	)

	var group errgroup.Group
	group.SetLimit(concurrency)
	for _, repo := range repos {
		group.Go(func() error {
			prs, errs := it.processRepository(ctx, provider, repo, settings, runOpts, cache)
			mu.Lock()
			totalPRs += len(prs)
			for _, err := range errs {
				failures = append(failures, fmt.Errorf("%s: %w", entities.RepoKey(repo), err))
			}
			mu.Unlock()
			return nil
		})
	}
	_ = group.Wait()

	return totalPRs, len(repos), failures
}

// logRepositoriesFound reports how many repositories the run found in an organization and,
// when the run is split, how many of them this shard takes. The line an unsplit run logs is
// left exactly as it was.
func logRepositoriesFound(org string, found, selected int, shard entities.Shard, concurrency int) {
	if !shard.IsSet() {
		logger.Infof("Found %d repositories in %q (processing up to %d in parallel)",
			found, org, concurrency)
		return
	}

	logger.Infof("Found %d repositories in %q; shard %s takes %d of them (processing up to %d in parallel)",
		found, org, shard, selected, concurrency)
}

// resolveConcurrency determines how many repositories to process in parallel.
// Precedence: CLI override (runOpts) > config file (settings) > built-in
// default. A zero value at a given level means "not set" and falls through to
// the next level; any explicitly set value below 1 is clamped to 1 (fully
// sequential).
func resolveConcurrency(settings *entities.Settings, runOpts RunOptions) int {
	concurrency := defaultRepoConcurrency
	if settings != nil && settings.Concurrency != 0 {
		concurrency = settings.Concurrency
	}
	if runOpts.Concurrency != 0 {
		concurrency = runOpts.Concurrency
	}
	if concurrency < 1 {
		concurrency = 1
	}
	return concurrency
}

// filterRepositories removes repositories that match the exclusion criteria
// defined in the settings (e.g. forks, archived repos, or anything in the
// global exclude_repos list).
func filterRepositories(
	repos []entities.Repository,
	settings *entities.Settings,
) []entities.Repository {
	if !settings.ExcludeForks && !settings.ExcludeArchived && len(settings.ExcludeRepos) == 0 {
		return repos
	}

	filtered := make([]entities.Repository, 0, len(repos))
	for _, repo := range repos {
		// The same predicates the project layer gets a second pass at, through
		// entities.ExcludesSelf. Sharing them is what keeps the two from drifting.
		if excluded, rule := entities.ExcludesSelf(settings, repo); excluded {
			logger.Infof("Skipping %s: matched %s", entities.RepoKey(repo), rule)
			continue
		}
		filtered = append(filtered, repo)
	}
	return filtered
}

// loadRepoSettings reads the target repository's `.autoupdate.yaml` over the provider API
// and returns the settings this repository is processed with, or nil when the file asks to
// be skipped.
//
// One fetch answers both questions the file can settle, because they come from the same
// document. Transient fetch and parse errors fail open -- on the operator's settings,
// unchanged -- so a flaky API call cannot silently disable every update in an organization.
func loadRepoSettings(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	settings *entities.Settings,
) *entities.Settings {
	key := entities.RepoKey(repo)

	config, err := support.LoadRemoteRepoConfig(ctx, provider, repo)
	if err != nil {
		logger.Warnf("Could not read %s for %s: %v (continuing without it)",
			entities.RepoConfigFile, key, err)
		return settings
	}

	if config.IsSkipped() {
		if config.Reason != "" {
			logger.Infof("Skipping %s: %s requested skip (%s)",
				key, entities.RepoConfigFile, config.Reason)
		} else {
			logger.Infof("Skipping %s: %s requested skip", key, entities.RepoConfigFile)
		}
		return nil
	}

	merged, err := entities.ApplyRepoOverlay(settings, config)
	if err != nil {
		logger.Warnf("Could not apply %s for %s: %v (continuing without it)",
			entities.RepoConfigFile, key, err)
		return settings
	}

	// The second pass filterRepositories could not do: it runs organization-wide, before
	// any repository's own file exists to be read.
	if excluded, rule := entities.ExcludesSelf(merged, repo); excluded {
		logger.Infof("Skipping %s: its own %s matched %s", key, entities.RepoConfigFile, rule)
		return nil
	}

	return merged
}

// applicableUpdater holds an updater and its resolved options.
type applicableUpdater struct {
	updater repositories.UpdaterRepository
	opts    entities.UpdateOptions
}

// processRepository runs all applicable updaters on a single repository.
// Updaters that implement LocalUpdater get the clone-based pipeline (clone once,
// branch per updater, signed commit, transport-detected push).
// Legacy updaters fall back to CreateUpdatePRs.
//
// It returns the pull requests it opened and its failures, which do not name the
// repository: the caller does.
func (it *RunCommand) processRepository(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	settings *entities.Settings,
	runOpts RunOptions,
	cache *support.SharedCache,
) ([]entities.PullRequest, []error) {
	// The repository's own configuration is the last layer. It is folded onto a copy, not
	// through the shared settings: this runs inside the per-organization fan-out, so a
	// layer that wrote through would leak one repository's configuration into another's.
	settings = loadRepoSettings(ctx, provider, repo, settings)
	if settings == nil {
		return nil, nil
	}

	localUpdaters, legacyUpdaters := it.collectApplicableUpdaters(ctx, provider, repo, settings, runOpts)

	var (
		allPRs   []entities.PullRequest
		failures []error
	)

	if len(localUpdaters) > 0 {
		prs, errs := it.processLocalUpdaters(ctx, provider, repo, settings, localUpdaters, cache)
		allPRs = append(allPRs, prs...)
		failures = append(failures, errs...)
	}

	for _, au := range legacyUpdaters {
		prs, err := au.updater.CreateUpdatePRs(ctx, provider, repo, au.opts)
		if err != nil {
			logger.Errorf(
				"[%s] Failed to update %s/%s: %v",
				au.updater.Name(), repo.Organization, repo.Name, err,
			)
			failures = append(failures, fmt.Errorf("[%s] failed to update: %w", au.updater.Name(), err))
			continue
		}

		for _, pr := range prs {
			logger.Infof("  Created PR #%d: %s (%s)", pr.ID, pr.Title, pr.URL)
		}
		allPRs = append(allPRs, prs...)
	}

	return allPRs, failures
}

// collectApplicableUpdaters partitions detected updaters into local and legacy groups.
func (it *RunCommand) collectApplicableUpdaters(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	settings *entities.Settings,
	runOpts RunOptions,
) ([]applicableUpdater, []applicableUpdater) {
	var local, legacy []applicableUpdater
	for _, u := range it.updaterRegistry.All() {
		if runOpts.UpdaterName != "" && u.Name() != runOpts.UpdaterName {
			continue
		}

		if updaterCfg, ok := settings.Updaters[u.Name()]; ok && !updaterCfg.IsEnabled() {
			continue
		}

		if !u.Detect(ctx, provider, repo) {
			continue
		}

		logger.Infof("[%s] Detected in %s/%s", u.Name(), repo.Organization, repo.Name)

		opts := entities.UpdateOptions{
			DryRun:                 runOpts.DryRun,
			Verbose:                runOpts.Verbose,
			AllowMajorUpdates:      entities.MajorUpdatesAllowed(settings),
			PrepareMajorMigrations: entities.PrepareMajorMigrationsEnabled(settings),
			ImageRegistries:        entities.ConfiguredImageRegistries(settings),
			ImageMirrors:           entities.ConfiguredImageMirrors(settings),
		}
		if updaterCfg, ok := settings.Updaters[u.Name()]; ok {
			opts.AutoComplete = updaterCfg.IsAutoComplete()
			if updaterCfg.TargetBranch != "" {
				opts.TargetBranch = updaterCfg.TargetBranch
			}
		}

		au := applicableUpdater{updater: u, opts: opts}
		if _, ok := u.(repositories.LocalUpdater); ok {
			local = append(local, au)
		} else {
			legacy = append(legacy, au)
		}
	}

	return local, legacy
}

// appliedUpdaterResult pairs the updater name with the result it returned
// from ApplyUpdates so the synthesis helpers can build a single aggregate
// commit and PR.
type appliedUpdaterResult struct {
	name   string
	result *repositories.LocalUpdateResult
}

// processLocalUpdaters clones the repository once and runs every applicable
// local updater against a single aggregate branch, producing one signed
// commit and one pull request that bundles all the changes. Per-updater
// failure isolation is handled via snapshot commits on BatchGitContext.
//
// With separate_pull_requests, the upgrades to some files go to pull requests of
// their own instead: the same clone assembles each on a branch of its own, one
// after the other (see pullRequestPass).
func (it *RunCommand) processLocalUpdaters(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	settings *entities.Settings,
	updaters []applicableUpdater,
	cache *support.SharedCache,
) ([]entities.PullRequest, []error) {
	passes := planPullRequestPasses(settings, repo, updaters, time.Now())

	if allDryRun(updaters) {
		logAggregateDryRun(updaters, repo, passes)
		return nil, nil
	}

	// Same-day idempotency: short-circuit before touching git if every pull
	// request this run would open already exists for the target branch on this day.
	pending, open := pendingPullRequestPasses(ctx, provider, repo, passes)
	if len(pending) == 0 {
		return nil, nil
	}

	// The clone base ref and the PR target ref must match so the aggregate
	// branch is not based on a different ref than the PR targets (which would
	// produce unexpected diffs and conflicts when TargetBranch is overridden).
	targetBranch := strings.TrimPrefix(
		resolveAggregateTargetBranch(repo, updaters), "refs/heads/",
	)

	// Everything this repository costs the run on disk lives in one directory --
	// the clone, and every cache, download and temporary file the updaters'
	// package managers write -- and it is removed on every way out of this
	// function: a pull request opened, nothing to upgrade, or a failure anywhere
	// from the clone onwards. Nothing accumulates from one repository to the next.
	workspace, err := support.NewRepositoryWorkspace()
	if err != nil {
		logger.Errorf("[autoupdate] Failed to prepare a workspace for %s/%s: %v",
			repo.Organization, repo.Name, err)
		return nil, []error{fmt.Errorf("failed to prepare a workspace: %w", err)}
	}
	// The run's shared cache is the one thing a repository leaves behind on purpose,
	// so it is weighed against the disk once the repository is done -- after its
	// workspace is gone (deferred calls run last-in, first-out), so the space the
	// repository gave back counts.
	defer cache.Trim()
	defer removeRepositoryWorkspace(workspace, repo)

	cloneURL := provider.CloneURL(repo)
	serviceType := gitlocal.ResolveServiceTypeFromURL(it.providerRegistry, cloneURL)
	authMethods := gitlocal.CollectBatchAuthMethods(
		it.providerRegistry, serviceType, provider.AuthToken(), settings, cloneURL,
	)

	gitOps := gitops.NewGitOperations(it.providerRegistry)
	batchCtx, err := gitlocal.CloneRepository(
		gitOps, cloneURL, targetBranch, authMethods, it.providerRegistry, workspace.RepoDir(),
	)
	if err != nil {
		logger.Errorf("Failed to clone %s/%s: %v", repo.Organization, repo.Name, err)
		return nil, []error{fmt.Errorf("failed to clone: %w", err)}
	}

	// Drop the dated branches left behind by earlier runs, closing their pull requests,
	// before today's branches are created. Reaching this point means a pull request this
	// run opens does not exist for today yet, so nothing is closed without a replacement
	// being opened for it; today's whose pull request is open are kept.
	if entities.CleanupEnabled(settings) {
		keep := slices.Concat([]string{targetBranch}, open)
		cleanupStaleAggregateBranches(ctx, batchCtx, provider, repo, settings, keep, authMethods)
	}

	return it.runPullRequestPasses(ctx, passContext{
		batchCtx:    batchCtx,
		workspace:   workspace,
		cache:       cache,
		provider:    provider,
		repo:        repo,
		settings:    settings,
		authMethods: authMethods,
		updaters:    updaters,
	}, pending)
}

// applyLocalUpdater runs one updater against the clone, holding the run's shared cache
// so it is never emptied under a go command. An updater that limits its builds
// (repositories.BuildLimiter) gets its build slot first and the cache second, and
// gives them back in the reverse order.
//
// The order is what keeps a queue from stalling the run. Trim waits for every Use to
// end, and every Use that starts while it waits waits for it; a repository that took
// the cache and then queued for a slot would keep the cache from being emptied for as
// long as the queue ahead of it, with the disk already low and every other repository
// stopped at its next Use.
func applyLocalUpdater(
	ctx context.Context,
	cache *support.SharedCache,
	updater repositories.UpdaterRepository,
	lu repositories.LocalUpdater,
	repoDir string,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) (*repositories.LocalUpdateResult, error) {
	if limiter, ok := updater.(repositories.BuildLimiter); ok {
		freeSlot, err := limiter.AcquireBuildSlot(ctx, repo)
		if err != nil {
			return nil, err
		}
		defer freeSlot()
	}

	release := cache.Use()
	defer release()
	return lu.ApplyUpdates(ctx, repoDir, provider, repo, opts)
}

// removeRepositoryWorkspace deletes the repository's workspace, and says so when
// it cannot: a workspace left behind is exactly the growth the workspace exists to
// prevent, and a deferred removal has no other way to report it.
func removeRepositoryWorkspace(workspace *support.RepositoryWorkspace, repo entities.Repository) {
	if err := workspace.Remove(); err != nil {
		logger.Warnf("[autoupdate] Could not remove the workspace of %s/%s: %v",
			repo.Organization, repo.Name, err)
		return
	}
	logger.Debugf("[autoupdate] Removed the workspace of %s/%s (%s)",
		repo.Organization, repo.Name, workspace.Root())
}

// runUpdatersOnBranch runs each applicable LocalUpdater against the shared
// worktree on the aggregate branch with snapshot-based failure isolation.
// On success with real changes, the snapshot advances so the next updater
// builds on top of it. On failure, the worktree hard-resets to the last
// known-good snapshot, discarding only the failing updater's partial writes.
//
// Every updater's scripts keep their package managers' caches in toolingDir,
// the repository's own, which is removed together with the clone -- except the
// Go caches, which go into the run's shared cache, held while the updater runs so
// it is never emptied under a go command (see applyLocalUpdater).
//
// It returns what the updaters applied and the failures it met, one per failing updater.
func runUpdatersOnBranch(
	ctx context.Context,
	batchCtx *gitlocal.BatchGitContext,
	toolingDir string,
	cache *support.SharedCache,
	updaters []applicableUpdater,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) ([]appliedUpdaterResult, []error) {
	snapshot, err := batchCtx.HeadHash()
	if err != nil {
		logger.Errorf("[autoupdate] Failed to resolve HEAD for %s/%s: %v",
			repo.Organization, repo.Name, err)
		return nil, []error{fmt.Errorf("failed to resolve HEAD: %w", err)}
	}

	var (
		applied  []appliedUpdaterResult
		failures []error
	)

	for _, au := range updaters {
		name := au.updater.Name()
		lu := au.updater.(repositories.LocalUpdater) //nolint:errcheck,forcetypeassert // checked at partition time

		if au.opts.DryRun {
			logger.Infof("[%s] [DRY RUN] Would apply updates to %s/%s via aggregate pipeline",
				name, repo.Organization, repo.Name)
			continue
		}

		opts := au.opts
		opts.ToolingDir = toolingDir
		opts.SharedToolingDir = cache.Dir()
		result, applyErr := applyLocalUpdater(ctx, cache, au.updater, lu, batchCtx.RepoDir(), provider, repo, opts)
		if applyErr != nil {
			if errors.Is(applyErr, repositories.ErrNoUpdatesNeeded) {
				logger.Infof("[%s] %s/%s: already up to date",
					name, repo.Organization, repo.Name)
				continue
			}
			logger.Errorf("[%s] Failed to apply updates to %s/%s: %v",
				name, repo.Organization, repo.Name, applyErr)
			failure := fmt.Errorf("[%s] failed to apply updates: %w", name, applyErr)
			if rbErr := batchCtx.RestoreSnapshot(snapshot); rbErr != nil {
				// A failed restore leaves the worktree in an unknown state,
				// so any subsequent updater would be building on top of a
				// potentially corrupted tree. Abort the repo entirely
				// instead of silently producing a tainted aggregate PR.
				logger.Errorf(
					"[%s] failed to restore snapshot after updater failure for %s/%s: "+
						"updater error: %v; restore error: %v",
					name, repo.Organization, repo.Name, applyErr, rbErr,
				)
				// Still one failure, the updater's, but the run's summary has to say why the
				// updaters after it never ran and the pull request was never opened.
				return nil, append(failures, fmt.Errorf(
					"%w; restoring the clone failed too, so the remaining updaters were skipped "+
						"and the pull request was not opened: %w", failure, rbErr,
				))
			}
			failures = append(failures, failure)
			continue
		}

		if result == nil {
			continue
		}

		failures = append(failures, partialFailures(name, repo, result)...)
		applied = append(applied, appliedUpdaterResult{name: name, result: result})
		logger.Infof("[%s] %s/%s: staged changes for aggregate PR",
			name, repo.Organization, repo.Name)

		hasChanges, hcErr := batchCtx.HasChanges()
		if hcErr != nil {
			logger.Warnf("[%s] Failed to detect changes after apply: %v", name, hcErr)
			continue
		}
		if !hasChanges {
			continue
		}

		newSnap, snapErr := batchCtx.AdvanceSnapshot(snapshot)
		if snapErr != nil {
			// If the snapshot fails to advance, a later updater failure
			// would RestoreSnapshot back to the older hash and discard
			// this updater's successful changes. Treat the advance
			// failure as fatal for the repo to preserve correctness.
			logger.Errorf(
				"[%s] failed to advance snapshot for %s/%s: %v",
				name, repo.Organization, repo.Name, snapErr,
			)
			return nil, append(failures, fmt.Errorf("[%s] failed to advance snapshot: %w", name, snapErr))
		}
		snapshot = newSnap
	}

	return applied, failures
}

// partialFailures returns what an updater could not do although it changed something.
func partialFailures(name string, repo entities.Repository, result *repositories.LocalUpdateResult) []error {
	if result.Failure == nil {
		return nil
	}
	logger.Errorf("[%s] Applied only part of the updates to %s/%s: %v",
		name, repo.Organization, repo.Name, result.Failure)
	return []error{fmt.Errorf("[%s] applied only part of the updates: %w", name, result.Failure)}
}

// commitPushAndOpenPR flattens the snapshot chain back into the worktree,
// builds the aggregate commit/PR text, signs and pushes the single commit,
// and opens the consolidated pull request for the pass. It returns the pull
// request, or the failure that kept it from being opened.
func (it *RunCommand) commitPushAndOpenPR(
	ctx context.Context,
	batchCtx *gitlocal.BatchGitContext,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	settings *entities.Settings,
	authMethods []transport.AuthMethod,
	pass pullRequestPass,
	applied []appliedUpdaterResult,
	updaters []applicableUpdater,
) (*entities.PullRequest, []error) {
	if flattenErr := batchCtx.FlattenToWorktree(); flattenErr != nil {
		logger.Errorf("[autoupdate] Failed to flatten worktree for %s/%s: %v",
			repo.Organization, repo.Name, flattenErr)
		return nil, []error{fmt.Errorf("failed to flatten worktree: %w", flattenErr)}
	}

	if pass.entry != nil {
		if scopeErr := verifySeparatePullRequest(batchCtx, pass); scopeErr != nil {
			logger.Errorf("[autoupdate] %s/%s: not opening the %s pull request: %v",
				repo.Organization, repo.Name, pass.label(), scopeErr)
			return nil, []error{fmt.Errorf("not opening the %s pull request: %w", pass.label(), scopeErr)}
		}
	}

	branchName := pass.branch
	commitMsg := nameSeparatePullRequest(buildAggregateCommitMessage(applied), pass)

	pushed, pushErr := batchCtx.CommitSignedAndPush(branchName, commitMsg, settings, authMethods)
	if pushErr != nil {
		logger.Errorf("[autoupdate] Failed to commit/push for %s/%s: %v",
			repo.Organization, repo.Name, pushErr)
		return nil, []error{fmt.Errorf("failed to commit/push %s: %w", branchName, pushErr)}
	}
	if !pushed {
		logger.Infof("[autoupdate] %s/%s: no net changes after apply, skipping PR",
			repo.Organization, repo.Name)
		return nil, nil
	}

	pr, createErr := provider.CreatePullRequest(ctx, repo, entities.PullRequestInput{
		SourceBranch: "refs/heads/" + branchName,
		TargetBranch: resolveAggregateTargetBranch(repo, updaters),
		Title:        nameSeparatePullRequest(buildAggregatePRTitle(applied), pass),
		Description:  support.FitPullRequestDescription(provider.Name(), buildPassPRDescription(pass, applied)),
		// The updaters that ran for this pull request decide, not every applicable one:
		// a separate pull request carries only the upgrades of the updaters that honour a
		// path scope, so an updater that asked for auto-complete and contributed nothing to
		// it must not complete it. The main pull request's pass holds every updater.
		AutoComplete: anyAutoComplete(pass.updaters),
	})
	if createErr != nil {
		logger.Errorf("[autoupdate] Failed to create PR for %s/%s: %v (branch %s was pushed and has no pull request)",
			repo.Organization, repo.Name, createErr, branchName)
		return nil, []error{fmt.Errorf(
			"failed to create PR (branch %s was pushed and has no pull request): %w", branchName, createErr,
		)}
	}

	logger.Infof("[autoupdate] Created PR #%d for %s/%s: %s",
		pr.ID, repo.Organization, repo.Name, pr.URL)

	if switchErr := batchCtx.SwitchToDefault(); switchErr != nil {
		logger.Warnf("[autoupdate] Failed to switch back to default branch: %v", switchErr)
	}

	return pr, nil
}

// buildAggregateBranchName returns the deterministic consolidated branch name for a
// given prefix and run timestamp, as `<prefix>YYYY-MM-DD` in UTC. Two invocations on
// the same UTC day for the same repo land on the same branch, which together with the
// PullRequestExists pre-check makes same-day re-runs idempotent without force-pushing
// over an under-review pull request.
//
// The prefix comes from entities.ResolveAggregateBranchPrefix, so the branch a run
// creates and the branches cleanup removes are always named by the same value.
func buildAggregateBranchName(prefix string, now time.Time) string {
	return prefix + now.UTC().Format("2006-01-02")
}

// buildAggregateCommitMessage synthesizes a single commit message that
// covers every updater that produced changes. For a single contributor
// the message passes through verbatim so the one-PR path is
// indistinguishable from the pre-refactor single-updater output.
func buildAggregateCommitMessage(applied []appliedUpdaterResult) string {
	if len(applied) == 1 {
		return applied[0].result.CommitMessage
	}

	var sb strings.Builder
	sb.WriteString("chore(deps): bumped dependencies via autoupdate\n\n")
	for _, a := range applied {
		fmt.Fprintf(&sb, "- [%s] %s\n", a.name, firstLine(a.result.CommitMessage))
	}
	return strings.TrimRight(sb.String(), "\n")
}

// buildAggregatePRTitle preserves the updater title for one updater and lists
// the contributors for multi-updater runs.
func buildAggregatePRTitle(applied []appliedUpdaterResult) string {
	if len(applied) == 1 {
		return applied[0].result.PRTitle
	}
	names := make([]string, 0, len(applied))
	for _, a := range applied {
		names = append(names, a.name)
	}
	return fmt.Sprintf("chore(deps): updated dependencies (%s)", strings.Join(names, ", "))
}

// buildAggregatePRDescription renders the PR body with one section per
// contributing updater, preserving each updater's original PR description
// so reviewers see the full context for every change.
func buildAggregatePRDescription(applied []appliedUpdaterResult) string {
	if len(applied) == 1 {
		return applied[0].result.PRDescription
	}

	var sb strings.Builder
	sb.WriteString("## Summary\n\n")
	sb.WriteString(
		"This pull request bundles updates from multiple autoupdate updaters into a single branch " +
			"so reviewers see the full set of changes for this repository in one place.\n\n",
	)
	sb.WriteString("Contributing updaters:\n\n")
	for _, a := range applied {
		fmt.Fprintf(&sb, "- `%s` — %s\n", a.name, firstLine(a.result.PRTitle))
	}
	sb.WriteString("\n---\n\n")
	for _, a := range applied {
		fmt.Fprintf(&sb, "## %s\n\n", a.name)
		if a.result.PRDescription != "" {
			sb.WriteString(a.result.PRDescription)
			sb.WriteString("\n\n")
		} else {
			sb.WriteString("_(no description provided by updater)_\n\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

// buildPassPRDescription is buildAggregatePRDescription, opened by a note saying
// which part of the repository the pull request carries when the run split its
// upgrades into several.
func buildPassPRDescription(pass pullRequestPass, applied []appliedUpdaterResult) string {
	description := buildAggregatePRDescription(applied)
	note := separatePullRequestNote(pass)
	if note == "" {
		return description
	}
	return note + "\n\n" + description
}

// resolveAggregateTargetBranch picks the target branch for the aggregate
// PR. All enabled updaters should agree (they read the same settings); if
// any one overrides TargetBranch we honor the first non-empty override
// for determinism.
func resolveAggregateTargetBranch(
	repo entities.Repository, updaters []applicableUpdater,
) string {
	for _, au := range updaters {
		if au.opts.TargetBranch != "" {
			return "refs/heads/" + au.opts.TargetBranch
		}
	}
	return repo.DefaultBranch
}

// anyAutoComplete returns true if at least one applicable updater requested
// auto-complete. The aggregate PR represents the same logical "bump
// dependencies" change every contributor individually requested, so honoring
// auto-complete when anyone asks for it preserves their intent.
func anyAutoComplete(updaters []applicableUpdater) bool {
	for _, au := range updaters {
		if au.opts.AutoComplete {
			return true
		}
	}
	return false
}

// allDryRun reports whether every applicable updater is running in dry-run
// mode, in which case the aggregate pipeline can short-circuit before
// cloning anything.
func allDryRun(updaters []applicableUpdater) bool {
	if len(updaters) == 0 {
		return false
	}
	for _, au := range updaters {
		if !au.opts.DryRun {
			return false
		}
	}
	return true
}

// logAggregateDryRun emits the dry-run summary line for an aggregate run
// where every applicable updater is dry-run, and names the separate pull
// requests the run would open besides.
func logAggregateDryRun(updaters []applicableUpdater, repo entities.Repository, passes []pullRequestPass) {
	names := make([]string, 0, len(updaters))
	for _, au := range updaters {
		names = append(names, au.updater.Name())
	}
	logger.Infof(
		"[autoupdate] [DRY RUN] Would apply %d updater(s) to %s/%s: %s",
		len(updaters), repo.Organization, repo.Name, strings.Join(names, ", "),
	)

	separate := make([]string, 0, len(passes))
	for _, pass := range passes {
		if pass.entry != nil {
			separate = append(separate, pass.entry.Name)
		}
	}
	if len(separate) > 0 {
		logger.Infof(
			"[autoupdate] [DRY RUN] %s/%s: the upgrades to the files of %s would go to pull requests of their own",
			repo.Organization, repo.Name, strings.Join(separate, ", "),
		)
	}
}

// firstLine returns the first newline-delimited segment of s, or s itself
// when there is no newline. Used to extract subject lines from multi-line
// commit messages and PR titles.
func firstLine(s string) string {
	if before, _, ok := strings.Cut(s, "\n"); ok {
		return before
	}
	return s
}
