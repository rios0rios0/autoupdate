package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/gitlocal"
	"github.com/rios0rios0/autoupdate/internal/support"
)

var (
	// errCloneMoved is returned when the clone's default branch is not where the run found it.
	errCloneMoved = errors.New("the default branch of the clone moved")
	// errCloneDirty is returned when the clone still holds changes after it was reset.
	errCloneDirty = errors.New("the clone still holds changes")
	// errOutsideSeparatePullRequest is returned when a separate pull request would carry a file
	// its entry does not cover.
	errOutsideSeparatePullRequest = errors.New("changes outside the files the pull request carries")
)

// pullRequestPass is one pull request a repository's run may open: the branch it is opened from,
// the separate_pull_requests entry it is for, and the updaters that run for it, each already given
// the part of the repository the pull request carries.
//
// A run opens one pull request per repository unless separate_pull_requests says otherwise, and then
// one for the rest of the repository plus one for every entry that applies to it. Each is assembled
// on a branch of its own, one after the other in the same clone, so the updaters that confine
// themselves to a part of the repository (repositories.PathScoper) run once for every pull request.
type pullRequestPass struct {
	branch string
	// entry is the separate_pull_requests entry the pass opens a pull request for; nil for the
	// repository's main pull request.
	entry *entities.SeparatePullRequest
	// split lists the entries the run opens separate pull requests for; empty when it opens one
	// pull request for the whole repository.
	split    []entities.SeparatePullRequest
	updaters []applicableUpdater
}

// scope returns the part of the repository the pass's pull request carries.
func (p pullRequestPass) scope() entities.PathScope {
	if p.entry == nil {
		return entities.NewPathScope(p.split, "")
	}
	return entities.NewPathScope(p.split, p.entry.Name)
}

// label names the pass in the log.
func (p pullRequestPass) label() string {
	if p.entry == nil {
		return "main"
	}
	return fmt.Sprintf("%q", p.entry.Name)
}

// planPullRequestPasses returns the pull requests a run may open for repo, the main one first.
//
// Only the updaters that honour a path scope can keep a file out of a pull request, so an entry is
// planned only when one of them applies to the repository: without one, separate_pull_requests has
// nothing to move, and the run is exactly the one it would be without the setting.
func planPullRequestPasses(
	settings *entities.Settings, repo entities.Repository, updaters []applicableUpdater, now time.Time,
) []pullRequestPass {
	prefix := entities.ResolveAggregateBranchPrefix(settings)
	main := pullRequestPass{
		branch:   buildAggregateBranchName(prefix, now),
		entry:    nil,
		split:    nil,
		updaters: updaters,
	}

	split := entities.SeparatePullRequestsFor(settings, repo)
	scoped := pathScopedUpdaters(updaters)
	if len(split) == 0 || len(scoped) == 0 {
		return []pullRequestPass{main}
	}

	main.split = split
	main.updaters = withPathScope(updaters, main.scope())
	passes := []pullRequestPass{main}
	for i := range split {
		pass := pullRequestPass{
			branch:   buildSeparateBranchName(prefix, split[i].Name, now),
			entry:    &split[i],
			split:    split,
			updaters: nil,
		}
		pass.updaters = withPathScope(scoped, pass.scope())
		passes = append(passes, pass)
	}
	return passes
}

// buildSeparateBranchName returns the branch of a separate pull request, `<prefix><name>-YYYY-MM-DD`
// in UTC. It carries the aggregate prefix, so stale-branch cleanup removes yesterday's the way it
// removes yesterday's main branch, and the date at the end, so no name can make it equal to the
// main branch of any day.
func buildSeparateBranchName(prefix, name string, now time.Time) string {
	return prefix + name + "-" + now.UTC().Format("2006-01-02")
}

// honoursPathScope reports whether updater confines ApplyUpdates to UpdateOptions.PathScope.
func honoursPathScope(updater repositories.UpdaterRepository) bool {
	scoper, ok := updater.(repositories.PathScoper)
	return ok && scoper.HonoursPathScope()
}

// pathScopedUpdaters returns the updaters that honour a path scope.
func pathScopedUpdaters(updaters []applicableUpdater) []applicableUpdater {
	var scoped []applicableUpdater
	for _, au := range updaters {
		if honoursPathScope(au.updater) {
			scoped = append(scoped, au)
		}
	}
	return scoped
}

// withPathScope returns copies of updaters in which every one that honours a path scope is given
// scope. The others keep the whole repository: they upgrade a project at a time and read no scope.
func withPathScope(updaters []applicableUpdater, scope entities.PathScope) []applicableUpdater {
	scoped := make([]applicableUpdater, 0, len(updaters))
	for _, au := range updaters {
		if honoursPathScope(au.updater) {
			au.opts.PathScope = scope
		}
		scoped = append(scoped, au)
	}
	return scoped
}

// pendingPullRequestPasses returns the passes whose pull request is not open yet, and the branches
// of those whose pull request is.
//
// This is the same-day idempotency check, made for every branch: a pass whose pull request is open
// is left alone, and its branch is kept out of stale-branch cleanup. A check that fails counts as no
// pull request, as it always has.
func pendingPullRequestPasses(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	passes []pullRequestPass,
) ([]pullRequestPass, []string) {
	var (
		pending []pullRequestPass
		open    []string
	)
	for _, pass := range passes {
		exists, err := provider.PullRequestExists(ctx, repo, pass.branch)
		if err != nil {
			logger.Warnf("[autoupdate] Failed to check existing PRs for %s/%s: %v",
				repo.Organization, repo.Name, err)
		} else if exists {
			logger.Infof("[autoupdate] PR already exists for %s/%s on branch %q, skipping",
				repo.Organization, repo.Name, pass.branch)
			open = append(open, pass.branch)
			continue
		}
		pending = append(pending, pass)
	}
	return pending, open
}

// passContext is what every pass of one repository works with.
type passContext struct {
	batchCtx    *gitlocal.BatchGitContext
	workspace   *support.RepositoryWorkspace
	cache       *support.SharedCache
	provider    repositories.ProviderRepository
	repo        entities.Repository
	settings    *entities.Settings
	authMethods []transport.AuthMethod
	// updaters are every applicable updater, whichever pass runs them: the pull request's target
	// branch and auto-complete are read from them.
	updaters []applicableUpdater
}

// runPullRequestPasses assembles and opens the pull request of every pass, one after the other in
// the same clone, and returns the pull requests it opened and the failures it met.
//
// Every pass starts where the first one did: on the default branch, at the commit the clone was
// made from, with nothing in the worktree. A pass that fails is recorded and the next one still
// runs; only a clone that cannot be put back stops the rest, because the next branch would carry
// what the failed pass left behind.
func (it *RunCommand) runPullRequestPasses(
	ctx context.Context, pc passContext, passes []pullRequestPass,
) ([]entities.PullRequest, []error) {
	var base plumbing.Hash
	if len(passes) > 1 {
		head, err := pc.batchCtx.HeadHash()
		if err != nil {
			logger.Errorf("[autoupdate] Failed to resolve HEAD for %s/%s: %v",
				pc.repo.Organization, pc.repo.Name, err)
			return nil, []error{fmt.Errorf("failed to resolve HEAD: %w", err)}
		}
		base = head
		warnDirectoryPatterns(pc.batchCtx.RepoDir(), pc.repo, passes)
	}

	var (
		prs      []entities.PullRequest
		failures []error
	)
	for i, pass := range passes {
		if i > 0 {
			if err := returnToBase(pc.batchCtx, base); err != nil {
				logger.Errorf("[autoupdate] %s/%s: could not return the clone to where it started, so the %s "+
					"pull request and the ones after it are not assembled: %v",
					pc.repo.Organization, pc.repo.Name, pass.label(), err)
				failures = append(failures, fmt.Errorf(
					"could not return the clone to where it started, so the %s pull request and the ones "+
						"after it are not assembled: %w", pass.label(), err,
				))
				break
			}
		}

		pr, errs := it.runPullRequestPass(ctx, pc, pass)
		failures = append(failures, errs...)
		if pr != nil {
			prs = append(prs, *pr)
		}
	}
	return prs, failures
}

// runPullRequestPass assembles one pull request on its own branch and opens it.
func (it *RunCommand) runPullRequestPass(
	ctx context.Context, pc passContext, pass pullRequestPass,
) (*entities.PullRequest, []error) {
	if branchErr := pc.batchCtx.CreateBranchFromDefault(pass.branch); branchErr != nil {
		logger.Errorf("[autoupdate] Failed to create branch %s for %s/%s: %v",
			pass.branch, pc.repo.Organization, pc.repo.Name, branchErr)
		return nil, []error{fmt.Errorf("failed to create branch %s: %w", pass.branch, branchErr)}
	}

	applied, failures := runUpdatersOnBranch(
		ctx, pc.batchCtx, pc.workspace.ToolingDir(), pc.cache, pass.updaters, pc.provider, pc.repo,
	)
	if len(applied) == 0 {
		if pass.entry == nil {
			logger.Infof("[autoupdate] %s/%s: no updaters produced changes",
				pc.repo.Organization, pc.repo.Name)
		} else {
			logger.Infof("[autoupdate] %s/%s: no updaters produced changes for the %s pull request",
				pc.repo.Organization, pc.repo.Name, pass.label())
		}
		return nil, failures
	}

	pr, pushFailures := it.commitPushAndOpenPR(
		ctx, pc.batchCtx, pc.provider, pc.repo, pc.settings, pc.authMethods, pass, applied, pc.updaters,
	)
	return pr, append(failures, pushFailures...)
}

// returnToBase puts the clone back where the repository's first pass started: on the default
// branch, at base, with nothing in the worktree. A pass that did not open its pull request leaves
// the clone elsewhere -- on its own branch, with its commit, or with upgrades it never committed --
// and the next pass branches from HEAD.
func returnToBase(batchCtx *gitlocal.BatchGitContext, base plumbing.Hash) error {
	if err := batchCtx.ResetToDefault(); err != nil {
		return fmt.Errorf("failed to reset the clone: %w", err)
	}

	head, err := batchCtx.HeadHash()
	if err != nil {
		return err
	}
	if head != base {
		return fmt.Errorf("%w: it is at %s, not at %s", errCloneMoved, head, base)
	}

	dirty, err := batchCtx.HasChanges()
	if err != nil {
		return fmt.Errorf("failed to inspect the clone: %w", err)
	}
	if dirty {
		return errCloneDirty
	}
	return nil
}

// verifySeparatePullRequest checks that a separate pull request is about to carry only the files
// its entry covers, besides the changelog every updater records its upgrades in.
//
// The updaters that run for it confine themselves to those files, so this finds nothing unless one
// of them does not. If one ever did, the upgrades to other files would reach a pull request
// reviewed as something else -- the deployments, say, carrying a module upgrade -- and the main
// pull request would carry them again.
func verifySeparatePullRequest(batchCtx *gitlocal.BatchGitContext, pass pullRequestPass) error {
	changed, err := batchCtx.ChangedPaths()
	if err != nil {
		return err
	}

	scope := pass.scope()
	isChangelog := support.ChangelogPaths(batchCtx.RepoDir())
	var outside []string
	for _, changedPath := range changed {
		if !scope.Includes(changedPath) && !isChangelog(changedPath) {
			outside = append(outside, changedPath)
		}
	}
	if len(outside) > 0 {
		return fmt.Errorf("%w: %s", errOutsideSeparatePullRequest, strings.Join(outside, ", "))
	}
	return nil
}

// warnDirectoryPatterns says so when a separate_pull_requests path names a directory of the clone.
// A pattern matches a whole path, so a directory's bare name covers none of the files inside it, and
// the upgrades the operator meant to send elsewhere would stay in the main pull request unremarked.
func warnDirectoryPatterns(repoDir string, repo entities.Repository, passes []pullRequestPass) {
	for _, pass := range passes {
		if pass.entry == nil {
			continue
		}
		for _, pattern := range pass.entry.DirectoryPatterns() {
			info, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(pattern)))
			if err != nil || !info.IsDir() {
				continue
			}
			logger.Warnf("[autoupdate] %s/%s: separate_pull_requests %q lists %q, which is a directory, and a "+
				"pattern matches whole paths, so it covers none of the files inside it; write %q for those",
				repo.Organization, repo.Name, pass.entry.Name, pattern, pattern+"/**")
		}
	}
}

// nameSeparatePullRequest names, at the end of text's first line, the separate pull request text is
// the commit message or the title of. The main pull request's text is returned as it is.
func nameSeparatePullRequest(text string, pass pullRequestPass) string {
	if pass.entry == nil {
		return text
	}
	subject, rest, found := strings.Cut(text, "\n")
	subject += " in " + pass.entry.Name
	if !found {
		return subject
	}
	return subject + "\n" + rest
}

// separatePullRequestNote says, above a pull request's description, which part of the repository it
// carries when the run split its upgrades; it is empty when the run opens one pull request.
func separatePullRequestNote(pass pullRequestPass) string {
	if pass.entry != nil {
		return fmt.Sprintf(
			"This pull request carries the upgrades to the files the `%s` entry of `separate_pull_requests` "+
				"covers (%s). The repository's other upgrades go to its main pull request.",
			pass.entry.Name, quotePatterns(pass.entry.Paths),
		)
	}
	if len(pass.split) == 0 {
		return ""
	}

	entries := make([]string, 0, len(pass.split))
	for _, entry := range pass.split {
		entries = append(entries, fmt.Sprintf("`%s` (%s)", entry.Name, quotePatterns(entry.Paths)))
	}
	return "`separate_pull_requests` sends the upgrades to some files to pull requests of their own, so " +
		"this one leaves them out: " + strings.Join(entries, ", ") + "."
}

// quotePatterns renders patterns as inline code, separated by commas.
func quotePatterns(patterns []string) string {
	quoted := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		quoted = append(quoted, "`"+pattern+"`")
	}
	return strings.Join(quoted, ", ")
}
