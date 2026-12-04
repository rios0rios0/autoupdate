package terraform_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const (
	// scopedModuleFile pins a module, outside the files the environments entry covers.
	scopedModuleFile = "modules/app/main.tf"
	// scopedImageFile pins an image, inside the files the environments entry covers.
	scopedImageFile = "environments/prod/terragrunt.hcl"
	// scopedChangelog is a changelog with nothing pending yet.
	scopedChangelog = "# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- added the stack\n"
)

// moduleRepo is the repository the module pin names.
func moduleRepo() entities.Repository {
	return entities.Repository{Organization: "example", Project: "modules", Name: "mod"}
}

// writeScopedRepository lays out a repository with a module pin, an image pin and a changelog.
func writeScopedRepository(t *testing.T) string {
	t.Helper()

	repoDir := t.TempDir()
	files := map[string]string{
		scopedModuleFile: "module \"app\" {\n  source = \"git::https://github.com/example/mod?ref=v1.0.0\"\n}\n",
		scopedImageFile:  "locals {\n  api_image = \"api:1.1.0\"\n}\n",
		"CHANGELOG.md":   scopedChangelog,
	}
	for name, content := range files {
		fullPath := filepath.Join(repoDir, filepath.FromSlash(name))
		// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
		require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o700))
		require.NoError(t, os.WriteFile(fullPath, []byte(content), 0o600))
	}
	return repoDir
}

// readScoped returns what the file at name holds now.
func readScoped(t *testing.T, repoDir, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(repoDir, filepath.FromSlash(name)))
	require.NoError(t, err)
	return string(content)
}

func TestApplyUpdatesHonoursPathScope(t *testing.T) {
	t.Parallel()

	split := []entities.SeparatePullRequest{{
		Name:         "environments",
		Paths:        []string{"environments/**"},
		Repositories: nil,
	}}
	cases := []struct {
		scenario      string
		scope         entities.PathScope
		moduleRef     string
		imageTag      string
		changelogHas  string
		changelogLack string
	}{
		{
			scenario:      "should upgrade only the pins of the files a separate pull request carries",
			scope:         entities.NewPathScope(split, "environments"),
			moduleRef:     "?ref=v1.0.0",
			imageTag:      "api:1.2.0",
			changelogHas:  "`1.2.0`",
			changelogLack: "`v1.1.0`",
		},
		{
			scenario:      "should leave the pins of the files a separate pull request carries to it",
			scope:         entities.NewPathScope(split, ""),
			moduleRef:     "?ref=v1.1.0",
			imageTag:      "api:1.1.0",
			changelogHas:  "`v1.1.0`",
			changelogLack: "`1.2.0`",
		},
	}
	for _, tc := range cases {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := writeScopedRepository(t)
			provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
				WithRepositories([]entities.Repository{moduleRepo(), apiRepo()}).
				WithTagsByRepository(map[string][]string{
					entities.RepoKey(moduleRepo()): {"v1.1.0", "v1.0.0"},
					entities.RepoKey(apiRepo()):    {"1.2.0", "1.1.0"},
				}).
				BuildSpy()
			updater := terraform.NewUpdaterRepositoryForTest(nil)

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, provider, consumerRepo(), entities.UpdateOptions{
				AllowMajorUpdates: true,
				PathScope:         tc.scope,
			})

			// then
			require.NoError(t, err)
			assert.Contains(t, readScoped(t, repoDir, scopedModuleFile), tc.moduleRef)
			assert.Contains(t, readScoped(t, repoDir, scopedImageFile), tc.imageTag)
			changelog := readScoped(t, repoDir, "CHANGELOG.md")
			assert.Contains(t, changelog, tc.changelogHas)
			assert.NotContains(t, changelog, tc.changelogLack, "the changelog must name only the pins in scope")
		})
	}

	t.Run("should declare that it honours a path scope", func(t *testing.T) {
		t.Parallel()

		// given
		var updater repositories.UpdaterRepository = terraform.NewUpdaterRepositoryForTest(nil)

		// when
		scoper, ok := updater.(repositories.PathScoper)

		// then
		require.True(t, ok)
		assert.True(t, scoper.HonoursPathScope())
	})
}
