package gitlocal_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatchChangedPaths(t *testing.T) {
	t.Parallel()

	t.Run("should list nothing when the worktree is clean", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := createTestRepoWithCommit(t)
		ctx := newBatchGitContext(t, repoDir)

		// when
		paths, err := ctx.ChangedPaths()

		// then
		require.NoError(t, err)
		assert.Empty(t, paths)
	})

	t.Run("should list modified, deleted and new files, sorted, with forward slashes", func(t *testing.T) {
		t.Parallel()

		// given -- a separate pull request must account for every file it would commit, and
		// the commit adds untracked files too
		repoDir := createTestRepoWithCommit(t)
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("modified"), 0o600))
		// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
		require.NoError(t, os.MkdirAll(filepath.Join(repoDir, "environments", "prod"), 0o700))
		require.NoError(t, os.WriteFile(
			filepath.Join(repoDir, "environments", "prod", "terragrunt.hcl"), []byte("new"), 0o600))
		ctx := newBatchGitContext(t, repoDir)

		// when
		paths, err := ctx.ChangedPaths()

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{"README.md", "environments/prod/terragrunt.hcl"}, paths)
	})

	t.Run("should list a deleted file", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := createTestRepoWithCommit(t)
		require.NoError(t, os.Remove(filepath.Join(repoDir, "README.md")))
		ctx := newBatchGitContext(t, repoDir)

		// when
		paths, err := ctx.ChangedPaths()

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{"README.md"}, paths)
	})

	t.Run("should leave out the files the repository ignores", func(t *testing.T) {
		t.Parallel()

		// given -- the commit never adds them, so they are not the pull request's
		repoDir := createTestRepoWithCommit(t)
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte("*.log\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "debug.log"), []byte("noise"), 0o600))
		ctx := newBatchGitContext(t, repoDir)

		// when
		paths, err := ctx.ChangedPaths()

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{".gitignore"}, paths)
	})
}
