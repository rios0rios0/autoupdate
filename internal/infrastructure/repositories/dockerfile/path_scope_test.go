package dockerfile_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/dockerfile"
)

func TestLocalScanAllDockerfilesHonoursPathScope(t *testing.T) {
	t.Parallel()

	split := []entities.SeparatePullRequest{{
		Name:         "deploy",
		Paths:        []string{"deploy/**"},
		Repositories: nil,
	}}
	cases := []struct {
		scenario string
		scope    entities.PathScope
		want     []string
	}{
		{
			"should scan every Dockerfile without a scope",
			entities.PathScope{},
			[]string{"Dockerfile", "deploy/Dockerfile"},
		},
		{"should scan only the Dockerfiles a separate pull request carries", entities.NewPathScope(split, "deploy"),
			[]string{"deploy/Dockerfile"}},
		{"should leave the Dockerfiles a separate pull request carries to it", entities.NewPathScope(split, ""),
			[]string{"Dockerfile"}},
	}
	for _, tc := range cases {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			for _, name := range []string{"Dockerfile", "deploy/Dockerfile"} {
				fullPath := filepath.Join(repoDir, filepath.FromSlash(name))
				// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
				require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o700))
				require.NoError(t, os.WriteFile(fullPath, []byte("FROM golang:1.25-alpine\n"), 0o600))
			}

			// when
			refs := dockerfile.LocalScanAllDockerfilesIn(repoDir, tc.scope)

			// then
			scanned := make([]string, 0, len(refs))
			for _, ref := range refs {
				scanned = append(scanned, filepath.ToSlash(ref.FilePath))
			}
			assert.ElementsMatch(t, tc.want, scanned)
		})
	}

	t.Run("should declare that it honours a path scope", func(t *testing.T) {
		t.Parallel()

		// given
		updater := dockerfile.NewUpdaterRepository()

		// when
		scoper, ok := updater.(repositories.PathScoper)

		// then
		require.True(t, ok)
		assert.True(t, scoper.HonoursPathScope())
	})
}
