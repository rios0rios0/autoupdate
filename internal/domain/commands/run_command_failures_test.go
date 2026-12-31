package commands_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	logger "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/commands"
	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	infraRepos "github.com/rios0rios0/autoupdate/internal/infrastructure/repositories"
	entitybuilders "github.com/rios0rios0/autoupdate/test/domain/entitybuilders"
	doubles "github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

func TestRunCommandRepositoryFailures(t *testing.T) {
	t.Parallel()

	t.Run("should keep processing the remaining repositories when one fails", func(t *testing.T) {
		t.Parallel()

		// given -- one at a time, so the failing repository is done before the others start
		cmd, updater := newRunOverRepositories(
			map[string]error{"broken-repo": errors.New("API error")},
			"broken-repo", "healthy-repo", "other-repo",
		)

		// when
		err := cmd.Execute(context.Background(), testOrgSettings(), commands.RunOptions{Concurrency: 1})

		// then
		require.ErrorIs(t, err, commands.ErrRunFailed)
		assert.Equal(t, []string{"broken-repo", "healthy-repo", "other-repo"}, attemptedRepositories(updater))
	})

	t.Run("should return no error when every repository succeeds", func(t *testing.T) {
		t.Parallel()

		// given
		cmd, updater := newRunOverRepositories(nil, "healthy-repo", "other-repo")

		// when
		err := cmd.Execute(context.Background(), testOrgSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"healthy-repo", "other-repo"}, attemptedRepositories(updater))
	})
}

// TestRunCommandFailureSummary is not parallel: it swaps the standard logger's hooks, which
// belong to the whole process.
func TestRunCommandFailureSummary(t *testing.T) {
	//nolint:paralleltest // swaps the standard logger's hooks
	t.Run("should name each failed repository and its error once every repository is processed", func(t *testing.T) {
		// given
		logs := captureLogs(t)
		cmd, _ := newRunOverRepositories(
			map[string]error{"repo-a": errors.New("API error"), "repo-c": errors.New("rate limited")},
			"repo-a", "repo-b", "repo-c",
		)

		// when
		err := cmd.Execute(context.Background(), testOrgSettings(), commands.RunOptions{Concurrency: 1})

		// then -- each failure is logged as it happens, and listed again at the end
		require.ErrorIs(t, err, commands.ErrRunFailed)
		assert.Equal(t, []string{
			"[terraform] Failed to update test-org/repo-a: API error",
			"[terraform] Failed to update test-org/repo-c: rate limited",
			"Failures in this run:",
			"  test-org/repo-a: [terraform] failed to update: API error",
			"  test-org/repo-c: [terraform] failed to update: rate limited",
		}, messagesAt(logs, logger.ErrorLevel))
	})

	//nolint:paralleltest // swaps the standard logger's hooks
	t.Run("should name the organization whose repositories could not be listed", func(t *testing.T) {
		// given
		logs := captureLogs(t)
		spy := doubles.NewSpyProviderRepositoryBuilder().
			WithProviderName("github").
			WithToken("test-token").
			WithDiscoverErr(errors.New("network error")).
			BuildSpy()
		providerRegistry := infraRepos.NewProviderRegistry()
		providerRegistry.Register("github", func(_ string) repositories.ProviderRepository { return spy })
		cmd := commands.NewRunCommand(providerRegistry, infraRepos.NewUpdaterRegistry())

		// when
		err := cmd.Execute(context.Background(), testOrgSettings(), commands.RunOptions{})

		// then
		require.ErrorIs(t, err, commands.ErrRunFailed)
		errorMessages := messagesAt(logs, logger.ErrorLevel)
		require.NotEmpty(t, errorMessages)
		assert.Equal(t, `  failed to discover repos in "test-org": network error`, errorMessages[len(errorMessages)-1])
	})

	t.Run("should open the pull request and still fail when an updater applied only a part", func(t *testing.T) {
		// given
		logs := captureLogs(t)
		t.Setenv("HOME", t.TempDir())
		updater := doubles.NewSpyLocalUpdaterRepositoryBuilder().
			WithUpdaterName("javascript").
			WithDetectResult(true).
			WithApplyUpdateFn(func(repoDir string, _ entities.UpdateOptions) (*repositories.LocalUpdateResult, error) {
				return &repositories.LocalUpdateResult{
					CommitMessage: "chore(deps): updated JavaScript dependencies",
					Failure:       errors.New("the package manager failed"),
				}, upgradeFile(repoDir)
			}).
			BuildSpy()
		cmd, spy := newLocalRunCommand(newBareRemoteWithBranches(t), updater)

		// when
		err := cmd.Execute(context.Background(), localRunSettings(), commands.RunOptions{})

		// then
		require.ErrorIs(t, err, commands.ErrRunFailed)
		assert.Len(t, spy.PRInputs, 1)
		errorMessages := messagesAt(logs, logger.ErrorLevel)
		require.NotEmpty(t, errorMessages)
		assert.Equal(t, "  org/repo: [javascript] applied only part of the updates: the package manager failed",
			errorMessages[len(errorMessages)-1])
	})

	t.Run("should say why the pull request was not opened when the clone cannot be restored", func(t *testing.T) {
		// given -- an updater that breaks the clone's index and fails, so restoring the clone fails too
		logs := captureLogs(t)
		t.Setenv("HOME", t.TempDir())
		updater := doubles.NewSpyLocalUpdaterRepositoryBuilder().
			WithUpdaterName("golang").
			WithDetectResult(true).
			WithApplyUpdateFn(func(repoDir string, _ entities.UpdateOptions) (*repositories.LocalUpdateResult, error) {
				breakErr := os.WriteFile(filepath.Join(repoDir, ".git", "index"), []byte("not an index"), 0o600)
				return nil, errors.Join(breakErr, errors.New("the package manager crashed"))
			}).
			BuildSpy()
		cmd, spy := newLocalRunCommand(newBareRemoteWithBranches(t), updater)

		// when
		err := cmd.Execute(context.Background(), localRunSettings(), commands.RunOptions{})

		// then
		require.ErrorIs(t, err, commands.ErrRunFailed)
		assert.Empty(t, spy.PRInputs)
		errorMessages := messagesAt(logs, logger.ErrorLevel)
		require.NotEmpty(t, errorMessages)
		assert.Contains(t, errorMessages[len(errorMessages)-1],
			"  org/repo: [golang] failed to apply updates: the package manager crashed; restoring the clone "+
				"failed too, so the remaining updaters were skipped and the pull request was not opened: ")
	})

	//nolint:paralleltest // swaps the standard logger's hooks
	t.Run("should list nothing when nothing failed", func(t *testing.T) {
		// given
		logs := captureLogs(t)
		cmd, _ := newRunOverRepositories(nil, "repo-a", "repo-b")

		// when
		err := cmd.Execute(context.Background(), testOrgSettings(), commands.RunOptions{})

		// then
		require.NoError(t, err)
		assert.Empty(t, messagesAt(logs, logger.ErrorLevel))
	})
}

// newRunOverRepositories builds a run over one organization, "test-org", holding the named
// repositories, with a legacy updater that opens a pull request on every one of them except
// those failures names, on which it fails with the error given.
func newRunOverRepositories(
	failures map[string]error, names ...string,
) (*commands.RunCommand, *doubles.SpyUpdaterRepository) {
	repos := make([]entities.Repository, 0, len(names))
	for _, name := range names {
		repos = append(repos, entitybuilders.NewRepositoryBuilder().
			WithID(name).
			WithName(name).
			WithOrganization("test-org").
			WithDefaultBranch("refs/heads/main").
			BuildRepository())
	}

	provider := doubles.NewSpyProviderRepositoryBuilder().
		WithProviderName("github").
		WithToken("test-token").
		WithRepositories(repos).
		BuildSpy()
	providerRegistry := infraRepos.NewProviderRegistry()
	providerRegistry.Register("github", func(_ string) repositories.ProviderRepository { return provider })

	updater := doubles.NewSpyUpdaterRepositoryBuilder().
		WithUpdaterName("terraform").
		WithDetectResult(true).
		WithPRs([]entities.PullRequest{{ID: 1, Title: "Update dep", URL: "https://example.com/pr/1"}}).
		BuildSpy()
	updater.CreatePRsErrByRepo = failures
	updaterRegistry := infraRepos.NewUpdaterRegistry()
	updaterRegistry.Register(updater)

	return commands.NewRunCommand(providerRegistry, updaterRegistry), updater
}

// testOrgSettings configures one GitHub provider over the organization "test-org".
func testOrgSettings() *entities.Settings {
	return entitybuilders.NewSettingsBuilder().
		WithProviders([]entities.ProviderConfig{
			entitybuilders.NewProviderConfigBuilder().
				WithType("github").
				WithToken("test-token").
				WithOrganizations([]string{"test-org"}).
				BuildProviderConfig(),
		}).
		BuildSettings()
}

// attemptedRepositories names the repositories the updater was asked to update, in order.
func attemptedRepositories(updater *doubles.SpyUpdaterRepository) []string {
	names := make([]string, 0, len(updater.CreatePRsCalls))
	for _, call := range updater.CreatePRsCalls {
		names = append(names, call.Repo.Name)
	}
	return names
}
