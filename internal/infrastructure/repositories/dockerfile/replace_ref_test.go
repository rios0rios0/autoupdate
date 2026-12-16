package dockerfile_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// TestApplyUpdatesRewritesOnlyTheClauseItMoves is sequential because it overrides a
// package-level function variable.
//
//nolint:paralleltest // package-level registry function is overridden
func TestApplyUpdatesRewritesOnlyTheClauseItMoves(t *testing.T) {
	t.Run("should not rewrite a reference that only ends with the one it moves", func(t *testing.T) {
		// given -- a cache's host ending with the moved image's, on an earlier line
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"cache.ghcr.io/example/app": {"1.2.3"},
			"ghcr.io/example/app":       {"1.2.3", "1.2.4"},
		}}
		content := "FROM cache.ghcr.io/example/app:1.2.3 AS base\nFROM ghcr.io/example/app:1.2.3\n"

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{}, content)

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM cache.ghcr.io/example/app:1.2.3 AS base\nFROM ghcr.io/example/app:1.2.4\n", after)
	})

	t.Run("should not rewrite a comment that names the reference before its clause", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app": {"1.2.3", "1.2.4"},
		}}
		content := "# built on ghcr.io/example/app:1.2.3 until the next release\n" +
			"FROM --platform=linux/amd64 ghcr.io/example/app:1.2.3 AS build # the base\n"

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{}, content)

		// then
		require.NoError(t, err)
		assert.Equal(t, "# built on ghcr.io/example/app:1.2.3 until the next release\n"+
			"FROM --platform=linux/amd64 ghcr.io/example/app:1.2.4 AS build # the base\n", after)
	})
}
