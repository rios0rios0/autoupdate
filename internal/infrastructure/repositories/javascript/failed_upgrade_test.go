package javascript_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/cmdrunner"
	jsUpdater "github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/javascript"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// The tests in this file guard one property: a project whose package manager
// failed is never reported as up to date.
func TestApplyUpdatesFailedUpgrade(t *testing.T) {
	t.Parallel()

	const (
		refused   = "error This project's package.json defines \"packageManager\": \"yarn@4.18.0\"\n"
		yarnFails = refused + "WARNING: yarn upgrade --latest had some errors (continuing anyway)\n"
	)

	t.Run("should fail with the output when the package manager failed and nothing changed", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := committedProject(t)

		// when
		result, err := applyWithOutput(t, repoDir, yarnFails)

		// then
		require.Error(t, err)
		require.NotErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Contains(t, err.Error(), refused)
		assert.Nil(t, result)
	})

	t.Run("should fail when the only change is the version npm synced into the lockfile", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := committedProject(t)
		writeFile(t, repoDir, "package-lock.json", `{"name":"demo","version":"1.0.1"}`)

		// when
		_, err := applyWithOutput(t, repoDir, "WARNING: npm update had some errors (continuing anyway)\n")

		// then
		require.Error(t, err)
		require.NotErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
	})

	t.Run("should keep the other changes and report the failure when the Node.js pin moved", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := committedProject(t)
		writeFile(t, repoDir, ".nvmrc", latestNodeVersion+"\n")

		// when
		result, err := applyWithOutput(t, repoDir, "NODE_VERSION_UPDATED=true\n"+yarnFails)

		// then
		require.NoError(t, err)
		require.ErrorContains(t, result.Failure, refused)
		assert.Equal(t, latestNodeVersion+"\n", readFile(t, repoDir, ".nvmrc"))
	})

	t.Run("should report no failure when npm install succeeds after npm update failed", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := committedProject(t)
		stubs := t.TempDir()
		writeExecutable(t, stubs, "npx", "#!/bin/bash\n")
		writeExecutable(t, stubs, "npm", "#!/bin/bash\n[ \"$1\" != update ]\n")
		output, scriptErr := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)
		require.NoError(t, scriptErr, "script failed:\n%s", output)
		require.Contains(t, output, "WARNING: npm update failed")

		// when
		_, err := applyWithOutput(t, repoDir, output)

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
	})
}

//nolint:paralleltest // overrides the package-level local runner
func TestExecuteLocalUpgradeFailedUpgrade(t *testing.T) {
	const (
		refused   = "error This project's package.json defines \"packageManager\": \"yarn@4.18.0\"\n"
		yarnFails = refused + "WARNING: yarn upgrade --latest had some errors (continuing anyway)\n"
	)

	t.Run("should report the failure and no change when only the package manager failed", func(t *testing.T) {
		// given
		repoDir := committedProject(t)
		defer jsUpdater.SetLocalCmdRunner(repositorydoubles.NewSpyScriptRunner(yarnFails))()

		// when
		result, err := jsUpdater.ExecuteLocalUpgrade(
			t.Context(),
			repoDir,
			&jsUpdater.VersionContext{BranchName: upgradeBranch},
			"yarn",
			jsUpdater.LocalUpgradeOptions{},
		)

		// then
		require.NoError(t, err)
		assert.False(t, result.HasChanges)
		require.ErrorContains(t, result.Failure, refused)
	})

	t.Run("should report no failure when the package manager only had nothing to do", func(t *testing.T) {
		// given
		repoDir := committedProject(t)
		defer jsUpdater.SetLocalCmdRunner(repositorydoubles.NewSpyScriptRunner("Done.\n"))()

		// when
		result, err := jsUpdater.ExecuteLocalUpgrade(
			t.Context(),
			repoDir,
			&jsUpdater.VersionContext{BranchName: upgradeBranch},
			"yarn",
			jsUpdater.LocalUpgradeOptions{},
		)

		// then
		require.NoError(t, err)
		assert.False(t, result.HasChanges)
		assert.NoError(t, result.Failure)
	})
}

// committedProject is a repository holding one committed npm project.
func committedProject(t *testing.T) string {
	t.Helper()

	repoDir := t.TempDir()
	writeFile(t, repoDir, "package.json", originalManifest)
	writeFile(t, repoDir, "package-lock.json", `{"name":"demo","version":"1.0.0"}`)
	writeFile(t, repoDir, ".nvmrc", pinnedNodeVersion+"\n")
	git(t, repoDir, "init", "--initial-branch=main")
	git(t, repoDir, "add", ".")
	git(t, repoDir, "commit", "-m", "initial commit")

	return repoDir
}

// applyWithOutput runs ApplyUpdates with an upgrade script that printed output.
func applyWithOutput(t *testing.T, repoDir, output string) (*repositories.LocalUpdateResult, error) {
	t.Helper()

	updater := jsUpdater.NewUpdaterRepositoryWithDepsExported(
		&repositorydoubles.StubVersionFetcher{Version: latestNodeVersion},
		repositorydoubles.NewStubCommandRunner(cmdrunner.RunResult{Output: output}),
	)

	return updater.ApplyUpdates(t.Context(), repoDir, nil, entities.Repository{}, entities.UpdateOptions{})
}
