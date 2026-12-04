package pipeline_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/pipeline"
)

func TestLocalScanAndDetermineUpgradesHonoursPathScope(t *testing.T) {
	t.Parallel()

	const workflow = `name: CI
on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/setup-go@v5
        with:
          go-version: '1.22.0'
`
	split := []entities.SeparatePullRequest{{
		Name:         "release",
		Paths:        []string{".github/workflows/release.yaml"},
		Repositories: nil,
	}}
	cases := []struct {
		scenario string
		scope    entities.PathScope
		want     []string
	}{
		{"should upgrade every workflow without a scope", entities.PathScope{},
			[]string{".github/workflows/ci.yaml", ".github/workflows/release.yaml"}},
		{"should upgrade only the workflows a separate pull request carries", entities.NewPathScope(split, "release"),
			[]string{".github/workflows/release.yaml"}},
		{"should leave the workflows a separate pull request carries to it", entities.NewPathScope(split, ""),
			[]string{".github/workflows/ci.yaml"}},
	}
	for _, tc := range cases {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()

			// given
			root := t.TempDir()
			writePipelineFile(t, root, ".github/workflows/ci.yaml", workflow)
			writePipelineFile(t, root, ".github/workflows/release.yaml", workflow)

			// when
			upgrades, fileContents := pipeline.LocalScanAndDetermineUpgradesIn(
				t.Context(), root, nil, map[string]string{"golang": "1.24.1"}, true, tc.scope,
			)

			// then
			require.Len(t, upgrades, len(tc.want))
			files := make([]string, 0, len(fileContents))
			for name := range fileContents {
				files = append(files, name)
			}
			assert.ElementsMatch(t, tc.want, files)
		})
	}

	t.Run("should declare that it honours a path scope", func(t *testing.T) {
		t.Parallel()

		// given
		updater := pipeline.NewUpdaterRepository()

		// when
		scoper, ok := updater.(repositories.PathScoper)

		// then
		require.True(t, ok)
		assert.True(t, scoper.HonoursPathScope())
	})
}
