package entities_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

func TestImageMirrorRuleUpstream(t *testing.T) {
	t.Parallel()

	t.Run("should read the rest of a reference under the prefix as the upstream repository", func(t *testing.T) {
		t.Parallel()

		// given
		rule := entities.ImageMirrorRule{Prefix: "mirror/dockerhub/", Registry: "docker.io"}

		// when
		upstream, ok := rule.Upstream("mirror/dockerhub/library/busybox")

		// then
		require.True(t, ok)
		assert.Equal(t, "library/busybox", upstream)
	})

	t.Run("should match the prefix by whole path segments only", func(t *testing.T) {
		t.Parallel()

		// given
		rule := entities.ImageMirrorRule{Prefix: "cache/ghcr", Registry: "ghcr.io"}

		// when
		_, ok := rule.Upstream("cache/ghcr-mirror/example/app")

		// then
		assert.False(t, ok)
	})

	t.Run("should not read the prefix alone as a repository", func(t *testing.T) {
		t.Parallel()

		// given
		rule := entities.ImageMirrorRule{Prefix: "cache/ghcr", Registry: "ghcr.io"}

		// when
		_, ok := rule.Upstream("cache/ghcr")

		// then
		assert.False(t, ok)
	})
}

func TestImageMirrorFor(t *testing.T) {
	t.Parallel()

	infra := entities.Repository{Organization: "example", Project: "platform", Name: "live-infra"}

	t.Run("should take the first rule covering the file whose prefix matches", func(t *testing.T) {
		t.Parallel()

		// given
		rules := []entities.ImageMirrorRule{
			{Prefix: "cache/ghcr", Registry: "ghcr.io", Paths: []string{"modules/**"}},
			{Prefix: "cache/ghcr", Registry: "registry.example.com"},
			{Prefix: "cache/ghcr", Registry: "ghcr.io"},
		}

		// when
		rule, upstream, ok := entities.ImageMirrorFor(rules, infra, "stacks/web/main.tf", "cache/ghcr/example/app")

		// then
		require.True(t, ok)
		assert.Equal(t, "registry.example.com", rule.Registry)
		assert.Equal(t, "example/app", upstream)
	})

	t.Run("should find nothing for a reference no prefix starts", func(t *testing.T) {
		t.Parallel()

		// given
		rules := []entities.ImageMirrorRule{{Prefix: "cache/ghcr", Registry: "ghcr.io"}}

		// when
		_, _, ok := entities.ImageMirrorFor(rules, infra, "stacks/web/main.tf", "ghcr.io/example/app")

		// then
		assert.False(t, ok)
	})
}

func TestValidateImageMirrors(t *testing.T) {
	t.Parallel()

	t.Run("should accept a path prefix and a prefix written with the cache's host", func(t *testing.T) {
		t.Parallel()

		// given
		rules := []entities.ImageMirrorRule{
			{Prefix: "mirror/dockerhub/", Registry: "docker.io"},
			{Prefix: "registry.example.com:5000/cache/ghcr", Registry: "ghcr.io", Paths: []string{"environments/**"}},
		}

		// when
		err := entities.ValidateImageMirrors(rules)

		// then
		require.NoError(t, err)
	})

	t.Run("should refuse a rule that cannot be used", func(t *testing.T) {
		t.Parallel()

		// given
		cases := map[string]entities.ImageMirrorRule{
			"an empty prefix":          {Prefix: "/", Registry: "docker.io"},
			"an uppercase path":        {Prefix: "mirror/DockerHub", Registry: "docker.io"},
			"a registry with a scheme": {Prefix: "mirror/dockerhub", Registry: "https://docker.io"},
			"a registry with a path":   {Prefix: "mirror/dockerhub", Registry: "docker.io/library"},
			"a broken path pattern":    {Prefix: "mirror/dockerhub", Registry: "docker.io", Paths: []string{"["}},
			"a broken repository glob": {
				Prefix:       "mirror/dockerhub",
				Registry:     "docker.io",
				Repositories: []string{"["},
			},
		}

		for name, rule := range cases {
			// when
			err := entities.ValidateImageMirrors([]entities.ImageMirrorRule{rule})

			// then
			require.ErrorIs(t, err, entities.ErrInvalidImageMirror, name)
		}
	})
}

func TestConfiguredImageMirrors(t *testing.T) {
	t.Parallel()

	t.Run("should answer nothing when there are no settings", func(t *testing.T) {
		t.Parallel()

		// given
		var settings *entities.Settings

		// when
		rules := entities.ConfiguredImageMirrors(settings)

		// then
		assert.Nil(t, rules)
	})
}

func TestImageMirrorsLayering(t *testing.T) {
	t.Parallel()

	t.Run("should read image_mirrors from the operator's configuration", func(t *testing.T) {
		t.Parallel()

		// given
		layer := operatorLayer(`
image_mirrors:
  - prefix: 'mirror/dockerhub'
    registry: 'docker.io'
    repositories: ['example/live-infra']
    paths: ['environments/**']
`)

		// when
		result, err := entities.ApplyLayer(&entities.Settings{}, layer)

		// then
		require.NoError(t, err)
		assert.Equal(t, []entities.ImageMirrorRule{{
			Prefix:       "mirror/dockerhub",
			Registry:     "docker.io",
			Repositories: []string{"example/live-infra"},
			Paths:        []string{"environments/**"},
		}}, result.ImageMirrors)
	})

	t.Run("should ignore image_mirrors from a repository's configuration", func(t *testing.T) {
		t.Parallel()

		// given
		base := &entities.Settings{
			ImageMirrors: []entities.ImageMirrorRule{{Prefix: "mirror/dockerhub", Registry: "docker.io"}},
		}
		layer := restrictedLayer(`
image_mirrors:
  - prefix: 'mirror/dockerhub'
    registry: 'elsewhere.example.net'
`)

		// when
		result, err := entities.ApplyLayer(base, layer)

		// then
		require.NoError(t, err)
		assert.Equal(t, base.ImageMirrors, result.ImageMirrors)
	})

	t.Run("should refuse settings whose rule cannot be used", func(t *testing.T) {
		t.Parallel()

		// given
		settings := &entities.Settings{
			ImageMirrors: []entities.ImageMirrorRule{{Prefix: "mirror/dockerhub", Registry: "https://docker.io"}},
		}

		// when
		err := entities.ValidateSettings(settings, false)

		// then
		require.ErrorIs(t, err, entities.ErrInvalidImageMirror)
	})
}
