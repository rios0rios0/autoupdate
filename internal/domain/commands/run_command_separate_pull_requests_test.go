package commands_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	logger "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/commands"
	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	domainRepos "github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const (
	// moduleFile stands for the files a repository's main pull request carries.
	moduleFile = "modules/app/main.tf"
	// environmentFile stands for the files the environments entry sends to a pull request of their own.
	environmentFile = "environments/prod/terragrunt.hcl"
)

// splitFiles is what the main branch of the remote these tests split holds.
func splitFiles() map[string]string {
	return map[string]string{
		moduleFile:      "module\n",
		environmentFile: "environment\n",
	}
}

// environmentsSettings configures a run that sends the upgrades under environments/ to a pull
// request of their own.
func environmentsSettings() *entities.Settings {
	settings := localRunSettings()
	settings.SeparatePullRequests = []entities.SeparatePullRequest{{
		Name:         "environments",
		Paths:        []string{"environments/**"},
		Repositories: nil,
	}}
	return settings
}

// todaysBranches returns the branches a run opens its pull requests from today: the main one and
// the environments one.
func todaysBranches() (string, string) {
	now := time.Now()
	return commands.BuildAggregateBranchName(entities.DefaultAggregateBranchPrefix, now),
		commands.BuildSeparateBranchName(entities.DefaultAggregateBranchPrefix, "environments", now)
}

// scopedUpgrade rewrites every one of files the scope it is given includes, the way a path-scoped
// updater upgrades only the files it walks into, and says what it upgraded.
func scopedUpgrade(
	files ...string,
) func(string, entities.UpdateOptions) (*domainRepos.LocalUpdateResult, error) {
	return func(repoDir string, opts entities.UpdateOptions) (*domainRepos.LocalUpdateResult, error) {
		upgraded := opts.PathScope.Filter(files)
		if len(upgraded) == 0 {
			return nil, domainRepos.ErrNoUpdatesNeeded
		}
		for _, file := range upgraded {
			if err := os.WriteFile(
				filepath.Join(repoDir, filepath.FromSlash(file)),
				[]byte("upgraded\n"),
				0o600,
			); err != nil {
				return nil, err
			}
		}
		title := "chore(deps): upgraded " + strings.Join(upgraded, ", ")
		return &domainRepos.LocalUpdateResult{CommitMessage: title, PRTitle: title, PRDescription: "Upgraded."}, nil
	}
}

// newScopedUpdater returns a spy updater that honours the path scope and upgrades files within it.
func newScopedUpdater(files ...string) *repositorydoubles.SpyPathScopedLocalUpdaterRepository {
	return repositorydoubles.NewSpyLocalUpdaterRepositoryBuilder().
		WithUpdaterName("terraform").
		WithDetectResult(true).
		WithApplyUpdateFn(scopedUpgrade(files...)).
		BuildPathScopedSpy()
}

// newBareRemoteWithFiles creates a bare repository whose main branch holds files, publishes every
// branch in divergent one commit ahead of main, and returns the repository's path.
func newBareRemoteWithFiles(t *testing.T, files map[string]string, divergent ...string) string {
	t.Helper()

	bareDir := t.TempDir()
	_, err := git.PlainInit(bareDir, true)
	require.NoError(t, err)

	workDir := t.TempDir()
	repo, err := git.PlainInit(workDir, false)
	require.NoError(t, err)
	_, err = repo.CreateRemote(&gitcfg.RemoteConfig{Name: "origin", URLs: []string{bareDir}})
	require.NoError(t, err)
	wt, err := repo.Worktree()
	require.NoError(t, err)

	commitFiles := func(contents map[string]string, message string) {
		for name, content := range contents {
			fullPath := filepath.Join(workDir, filepath.FromSlash(name))
			// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
			require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o700))
			require.NoError(t, os.WriteFile(fullPath, []byte(content), 0o600))
			_, addErr := wt.Add(name)
			require.NoError(t, addErr)
		}
		_, commitErr := wt.Commit(message, &git.CommitOptions{
			Author: &object.Signature{Name: "Test", Email: "test@test.com", When: time.Now()},
		})
		require.NoError(t, commitErr)
	}
	commitFiles(files, "initial commit")

	head, err := repo.Head()
	require.NoError(t, err)
	refSpecs := []gitcfg.RefSpec{gitcfg.RefSpec("+" + head.Name().String() + ":refs/heads/main")}
	for _, branch := range divergent {
		require.NoError(t, wt.Checkout(&git.CheckoutOptions{
			Branch: plumbing.NewBranchReferenceName(branch), Create: true, Hash: head.Hash(),
		}))
		commitFiles(map[string]string{"left-behind.txt": branch + "\n"}, "an earlier run's commit")
		refSpecs = append(refSpecs, gitcfg.RefSpec("refs/heads/"+branch+":refs/heads/"+branch))
	}
	require.NoError(t, repo.Push(&git.PushOptions{RemoteName: "origin", RefSpecs: refSpecs}))

	bare, err := git.PlainOpen(bareDir)
	require.NoError(t, err)
	require.NoError(t, bare.Storer.SetReference(
		plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.ReferenceName("refs/heads/main")),
	))
	return bareDir
}

// remoteBranch returns the commit branch points at in the bare remote, and whether it exists.
func remoteBranch(t *testing.T, bareDir, branch string) (plumbing.Hash, bool) {
	t.Helper()

	repo, err := git.PlainOpen(bareDir)
	require.NoError(t, err)
	ref, err := repo.Reference(plumbing.NewBranchReferenceName(branch), true)
	if err != nil {
		return plumbing.ZeroHash, false
	}
	return ref.Hash(), true
}

// changedOnBranch returns the files branch changes against main in the bare remote, sorted.
func changedOnBranch(t *testing.T, bareDir, branch string) []string {
	t.Helper()

	repo, err := git.PlainOpen(bareDir)
	require.NoError(t, err)
	tree := func(name string) *object.Tree {
		ref, refErr := repo.Reference(plumbing.NewBranchReferenceName(name), true)
		require.NoError(t, refErr, "the remote should have the branch %s", name)
		commit, commitErr := repo.CommitObject(ref.Hash())
		require.NoError(t, commitErr)
		commitTree, treeErr := commit.Tree()
		require.NoError(t, treeErr)
		return commitTree
	}

	changes, err := object.DiffTree(tree("main"), tree(branch))
	require.NoError(t, err)
	paths := make([]string, 0, len(changes))
	for _, change := range changes {
		name := change.To.Name
		if name == "" {
			name = change.From.Name
		}
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths
}

// pullRequestFrom returns the pull request the run opened from branch.
func pullRequestFrom(
	t *testing.T, spy *repositorydoubles.SpyProviderRepository, branch string,
) entities.PullRequestInput {
	t.Helper()

	for _, input := range spy.PRInputs {
		if input.SourceBranch == "refs/heads/"+branch {
			return input
		}
	}
	require.Failf(t, "no pull request was opened", "from the branch %s", branch)
	return entities.PullRequestInput{}
}

// TestRunCommandSeparatePullRequests is not parallel: it points HOME at an empty directory with
// t.Setenv, for the reason TestRunCommandLeavesNothingBehind gives.
func TestRunCommandSeparatePullRequests(t *testing.T) {
	t.Run("should open one pull request with every upgrade when nothing is split", func(t *testing.T) {
		// given
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, _ := todaysBranches()
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile))

		// when
		err := cmd.Execute(context.Background(), localRunSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 1)
		assert.Equal(t, []string{environmentFile, moduleFile}, changedOnBranch(t, remoteDir, mainBranch))
		assert.Equal(t, []string{mainBranch}, spy.PRExistsBranches)
		assert.NotContains(t, spy.PRInputs[0].Description, "separate_pull_requests")
	})

	t.Run("should open a pull request for the rest and one for the entry's files", func(t *testing.T) {
		// given
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, envBranch := todaysBranches()
		updater := newScopedUpdater(moduleFile, environmentFile)
		cmd, spy := newLocalRunCommand(remoteDir, updater)

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 2)
		assert.Equal(t, 2, updater.ApplyCallCount, "a path-scoped updater runs once for every pull request")
		assert.Equal(t, []string{moduleFile}, changedOnBranch(t, remoteDir, mainBranch))
		assert.Equal(t, []string{environmentFile}, changedOnBranch(t, remoteDir, envBranch))
		assert.ElementsMatch(t, []string{mainBranch, envBranch}, spy.PRExistsBranches)

		main := pullRequestFrom(t, spy, mainBranch)
		assert.Equal(t, "chore(deps): upgraded "+moduleFile, main.Title)
		assert.Contains(t, main.Description, "this one leaves them out: `environments` (`environments/**`)")

		separate := pullRequestFrom(t, spy, envBranch)
		assert.Equal(t, "chore(deps): upgraded "+environmentFile+" in environments", separate.Title)
		assert.True(t, strings.HasPrefix(separate.Description,
			"This pull request carries the upgrades to the files the `environments` entry"))
		assert.Equal(t, "refs/heads/main", separate.TargetBranch)
	})

	t.Run("should split the pull request a repository's own file asks to split", func(t *testing.T) {
		// given -- the operator configures nothing; the repository's .autoupdate.yaml does
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, envBranch := todaysBranches()
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile))
		spy.ExistingFiles = map[string]bool{entities.RepoConfigFile: true}
		spy.FileContents = map[string]string{entities.RepoConfigFile: "separate_pull_requests:\n" +
			"  - name: 'environments'\n" +
			"    paths: ['environments/**']\n"}

		// when
		err := cmd.Execute(context.Background(), localRunSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 2)
		assert.Equal(t, []string{moduleFile}, changedOnBranch(t, remoteDir, mainBranch))
		assert.Equal(t, []string{environmentFile}, changedOnBranch(t, remoteDir, envBranch))
	})

	t.Run("should keep an updater that upgrades whole projects in the main pull request", func(t *testing.T) {
		// given -- a package manager upgrades a project at a time, so it cannot be split by path
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, envBranch := todaysBranches()
		nestedModule := "environments/prod/tools/go.mod"
		var scopes []entities.PathScope
		project := repositorydoubles.NewSpyLocalUpdaterRepositoryBuilder().
			WithUpdaterName("golang").
			WithDetectResult(true).
			WithApplyUpdateFn(func(repoDir string, opts entities.UpdateOptions) (*domainRepos.LocalUpdateResult, error) {
				scopes = append(scopes, opts.PathScope)
				fullPath := filepath.Join(repoDir, filepath.FromSlash(nestedModule))
				// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
				if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
					return nil, err
				}
				return &domainRepos.LocalUpdateResult{
					CommitMessage: "chore(deps): updated Go modules", PRTitle: "chore(deps): updated Go modules",
				}, os.WriteFile(fullPath, []byte("module example.com/tools\n"), 0o600)
			}).
			BuildSpy()
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile), project)

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 2)
		require.Len(t, scopes, 1, "an updater that cannot be scoped runs once, for the main pull request")
		assert.True(t, scopes[0].IsWholeRepository())
		assert.Equal(t, []string{nestedModule, moduleFile}, changedOnBranch(t, remoteDir, mainBranch))
		assert.Equal(t, []string{environmentFile}, changedOnBranch(t, remoteDir, envBranch))
	})

	t.Run("should auto-complete only the pull request an updater asking for it contributes to", func(t *testing.T) {
		// given -- the Go updater asks for auto-complete and cannot be scoped, so it only ever
		// contributes to the main pull request
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, envBranch := todaysBranches()
		project := repositorydoubles.NewSpyLocalUpdaterRepositoryBuilder().
			WithUpdaterName("golang").
			WithDetectResult(true).
			WithApplyUpdateFn(func(string, entities.UpdateOptions) (*domainRepos.LocalUpdateResult, error) {
				return nil, domainRepos.ErrNoUpdatesNeeded
			}).
			BuildSpy()
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile), project)
		settings := environmentsSettings()
		enabled := true
		settings.Updaters = map[string]entities.UpdaterConfig{
			"golang": {Enabled: &enabled, AutoComplete: &enabled, TargetBranch: ""},
		}

		// when
		err := cmd.Execute(context.Background(), settings, commands.RunOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 2)
		assert.True(t, pullRequestFrom(t, spy, mainBranch).AutoComplete)
		assert.False(t, pullRequestFrom(t, spy, envBranch).AutoComplete)
	})

	t.Run("should open one pull request when no updater can split the repository", func(t *testing.T) {
		// given
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, _ := todaysBranches()
		project := repositorydoubles.NewSpyLocalUpdaterRepositoryBuilder().
			WithUpdaterName("golang").
			WithDetectResult(true).
			WithApplyUpdateFn(scopedUpgrade(moduleFile, environmentFile)).
			BuildSpy()
		cmd, spy := newLocalRunCommand(remoteDir, project)

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then the run is the one it would be without the setting
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 1)
		assert.Equal(t, []string{mainBranch}, spy.PRExistsBranches)
		assert.Equal(t, []string{environmentFile, moduleFile}, changedOnBranch(t, remoteDir, mainBranch))
		assert.NotContains(t, spy.PRInputs[0].Description, "separate_pull_requests")
	})

	t.Run("should leave a pull request already open today alone and open the other one", func(t *testing.T) {
		// given -- an earlier run today opened the main pull request, and its separate one failed
		t.Setenv("HOME", t.TempDir())
		mainBranch, envBranch := todaysBranches()
		remoteDir := newBareRemoteWithFiles(t, splitFiles(), mainBranch)
		openHead, _ := remoteBranch(t, remoteDir, mainBranch)
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile))
		spy.PRExistsByBranch = map[string]bool{mainBranch: true}

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 1)
		assert.Equal(t, "refs/heads/"+envBranch, spy.PRInputs[0].SourceBranch)
		assert.NotContains(t, spy.PRClosedBranches, mainBranch, "the open pull request must not be closed")
		head, exists := remoteBranch(t, remoteDir, mainBranch)
		assert.True(t, exists, "the open pull request's branch must not be deleted")
		assert.Equal(t, openHead, head)
		assert.Equal(t, []string{environmentFile}, changedOnBranch(t, remoteDir, envBranch))
	})

	t.Run("should not clone the repository when every pull request is open today", func(t *testing.T) {
		// given
		t.Setenv("HOME", t.TempDir())
		mainBranch, envBranch := todaysBranches()
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		updater := newScopedUpdater(moduleFile, environmentFile)
		cmd, spy := newLocalRunCommand(remoteDir, updater)
		spy.PRExistsByBranch = map[string]bool{mainBranch: true, envBranch: true}

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		assert.Empty(t, spy.PRInputs)
		assert.Zero(t, updater.ApplyCallCount)
	})

	t.Run("should recreate today's branch whose pull request was never opened", func(t *testing.T) {
		// given -- an earlier run today pushed the branch and then failed to open its pull request
		t.Setenv("HOME", t.TempDir())
		_, envBranch := todaysBranches()
		remoteDir := newBareRemoteWithFiles(t, splitFiles(), envBranch)
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile))

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then the push is not forced, so the leftover had to go first
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 2)
		assert.Equal(t, []string{environmentFile}, changedOnBranch(t, remoteDir, envBranch))
	})

	t.Run("should still assemble the next pull request when the one before it fails", func(t *testing.T) {
		// given -- with cleanup off, a leftover of today's main branch rejects its push, which
		// leaves the clone on that branch with a commit the next pull request must not carry
		t.Setenv("HOME", t.TempDir())
		mainBranch, envBranch := todaysBranches()
		remoteDir := newBareRemoteWithFiles(t, splitFiles(), mainBranch)
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile))
		settings := environmentsSettings()
		disabled := false
		settings.CleanupStaleBranches = &disabled

		// when
		err := cmd.Execute(context.Background(), settings, commands.RunOptions{})

		// then
		require.ErrorIs(t, err, commands.ErrRunFailed)
		require.Len(t, spy.PRInputs, 1)
		assert.Equal(t, "refs/heads/"+envBranch, spy.PRInputs[0].SourceBranch)
		assert.Equal(t, []string{environmentFile}, changedOnBranch(t, remoteDir, envBranch))
	})

	t.Run("should warn when a pattern names a directory, which covers none of its files", func(t *testing.T) {
		// given -- `environments` alone is a file of that name, not the files under it
		t.Setenv("HOME", t.TempDir())
		logs := captureLogs(t)
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, envBranch := todaysBranches()
		cmd, spy := newLocalRunCommand(remoteDir, newScopedUpdater(moduleFile, environmentFile))
		settings := environmentsSettings()
		settings.SeparatePullRequests[0].Paths = []string{"environments"}

		// when
		err := cmd.Execute(context.Background(), settings, commands.RunOptions{})

		// then the upgrades stay in the main pull request, and the run says why
		require.NoError(t, err)
		require.Len(t, spy.PRInputs, 1)
		assert.Equal(t, []string{environmentFile, moduleFile}, changedOnBranch(t, remoteDir, mainBranch))
		_, pushed := remoteBranch(t, remoteDir, envBranch)
		assert.False(t, pushed)
		warnings := strings.Join(messagesAt(logs, logger.WarnLevel), "\n")
		assert.Contains(t, warnings, `lists "environments", which is a directory`)
		assert.Contains(t, warnings, `write "environments/**" for those`)
	})

	t.Run("should not open a separate pull request that carries files outside its entry", func(t *testing.T) {
		// given -- an updater that claims to honour the scope and does not
		t.Setenv("HOME", t.TempDir())
		remoteDir := newBareRemoteWithFiles(t, splitFiles())
		mainBranch, envBranch := todaysBranches()
		leaky := repositorydoubles.NewSpyLocalUpdaterRepositoryBuilder().
			WithUpdaterName("terraform").
			WithDetectResult(true).
			WithApplyUpdateFn(func(repoDir string, opts entities.UpdateOptions) (*domainRepos.LocalUpdateResult, error) {
				result, err := scopedUpgrade(moduleFile, environmentFile)(repoDir, opts)
				if err != nil {
					return nil, err
				}
				return result, os.WriteFile(
					filepath.Join(repoDir, filepath.FromSlash(moduleFile)),
					[]byte("leaked\n"),
					0o600,
				)
			}).
			BuildPathScopedSpy()
		cmd, spy := newLocalRunCommand(remoteDir, leaky)

		// when
		err := cmd.Execute(context.Background(), environmentsSettings(), commands.RunOptions{})

		// then
		require.ErrorIs(t, err, commands.ErrRunFailed)
		require.Len(t, spy.PRInputs, 1)
		assert.Equal(t, "refs/heads/"+mainBranch, spy.PRInputs[0].SourceBranch)
		_, pushed := remoteBranch(t, remoteDir, envBranch)
		assert.False(t, pushed, "the separate pull request's branch must not be pushed")
	})
}

func TestReturnToBase(t *testing.T) {
	t.Parallel()

	t.Run("should put the clone back on the default branch at the base, clean", func(t *testing.T) {
		t.Parallel()

		// given -- a pass that did not open its pull request left the clone on its own branch,
		// with a commit and an upgrade it never committed
		batchCtx := cloneBatchContext(t, newBareRemoteWithBranches(t))
		base, err := batchCtx.HeadHash()
		require.NoError(t, err)
		require.NoError(t, batchCtx.CreateBranchFromDefault("chore/autoupdate-environments-2026-07-21"))
		commitOnClone(t, batchCtx.RepoDir(), "committed\n")
		require.NoError(t, os.WriteFile(filepath.Join(batchCtx.RepoDir(), "new.txt"), []byte("left\n"), 0o600))

		// when
		err = commands.ReturnToBase(batchCtx, base)

		// then
		require.NoError(t, err)
		head, headErr := batchCtx.HeadHash()
		require.NoError(t, headErr)
		assert.Equal(t, base, head)
		dirty, dirtyErr := batchCtx.HasChanges()
		require.NoError(t, dirtyErr)
		assert.False(t, dirty)
	})

	t.Run("should refuse to go on when the default branch is not where the run found it", func(t *testing.T) {
		t.Parallel()

		// given -- the next pass would branch from a commit nobody reviewed
		batchCtx := cloneBatchContext(t, newBareRemoteWithBranches(t))
		base, err := batchCtx.HeadHash()
		require.NoError(t, err)
		commitOnClone(t, batchCtx.RepoDir(), "moved\n")

		// when
		err = commands.ReturnToBase(batchCtx, base)

		// then
		require.ErrorIs(t, err, commands.ErrCloneMoved)
	})
}

// commitOnClone commits README.md with content on whatever branch the clone at repoDir is on.
func commitOnClone(t *testing.T, repoDir, content string) {
	t.Helper()

	repo, err := git.PlainOpen(repoDir)
	require.NoError(t, err)
	wt, err := repo.Worktree()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte(content), 0o600))
	_, err = wt.Add("README.md")
	require.NoError(t, err)
	_, err = wt.Commit("a commit the run did not make", &git.CommitOptions{
		Author: &object.Signature{Name: "Test", Email: "test@test.com", When: time.Now()},
	})
	require.NoError(t, err)
}
