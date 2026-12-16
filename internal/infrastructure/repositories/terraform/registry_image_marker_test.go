package terraform_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const thirdDigest = "sha256:" + "3333333333333333333333333333333333333333333333333333333333333333"

// applyImageUpdates writes files into a fresh repository, applies the image upgrades images
// answers for, and returns the repository.
func applyImageUpdates(
	t *testing.T,
	files map[string]string,
	images *repositorydoubles.StubImageRegistryRepository,
	opts entities.UpdateOptions,
) string {
	t.Helper()

	repoDir := t.TempDir()
	for path, content := range files {
		writeRepoFile(t, repoDir, path, content)
	}
	updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)
	_, err := updater.ApplyUpdates(t.Context(), repoDir, emptyProvider(), consumerRepo(), opts)
	if !errors.Is(err, repositories.ErrNoUpdatesNeeded) {
		require.NoError(t, err)
	}
	return repoDir
}

func TestApplyUpdatesMovesTagsAnImageMarkerNames(t *testing.T) {
	t.Parallel()

	t.Run("should move a marked tag in each place a tag is written", func(t *testing.T) {
		t.Parallel()

		// given
		content := `variable "app_version" {
  default = "2.29.0" # autoupdate:image ghcr.io/example/app
}

locals {
  proxy_tag = "v0.15.0" // autoupdate:image quay.io/brancz/kube-rbac-proxy
}

resource "helm_release" "web" {
  values = [yamlencode({ image = { tag = "1.25.4-alpine" /* autoupdate:image nginxinc/nginx-unprivileged */ } })]

  set {
    name  = "image.tag"
    value = "1.2.3" # autoupdate:image registry.example.com/team/app
  }
}
`
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app":                   {"2.29.0", "2.31.0"},
			"quay.io/brancz/kube-rbac-proxy":        {"v0.15.0", "v0.18.1"},
			"docker.io/nginxinc/nginx-unprivileged": {"1.25.4-alpine", "1.26.2-alpine"},
			"registry.example.com/team/app":         {"1.2.3", "1.4.0"},
		}}

		// when
		repoDir := applyImageUpdates(t, map[string]string{"stacks/web/main.tf": content}, images,
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Equal(t, `variable "app_version" {
  default = "2.31.0" # autoupdate:image ghcr.io/example/app
}

locals {
  proxy_tag = "v0.18.1" // autoupdate:image quay.io/brancz/kube-rbac-proxy
}

resource "helm_release" "web" {
  values = [yamlencode({ image = { tag = "1.26.2-alpine" /* autoupdate:image nginxinc/nginx-unprivileged */ } })]

  set {
    name  = "image.tag"
    value = "1.4.0" # autoupdate:image registry.example.com/team/app
  }
}
`, readRepoFile(t, repoDir, "stacks/web/main.tf"))
	})

	t.Run("should move a marked tag and its digest under a mirror prefix", func(t *testing.T) {
		t.Parallel()

		// given
		content := `inputs = {
  app_tag = "1.2.0@` + oldDigest + `" # autoupdate:image cache/ghcr/example/app
}
`
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.0", "1.3.0"}},
			Digests: map[string]string{"ghcr.io/example/app:1.3.0": newDigest},
		}

		// when
		repoDir := applyImageUpdates(t, map[string]string{"environments/web/root.hcl": content}, images,
			entities.UpdateOptions{AllowMajorUpdates: true, ImageMirrors: []entities.ImageMirrorRule{
				{Prefix: "cache/ghcr", Registry: "ghcr.io"},
			}})

		// then
		assert.Equal(t, `inputs = {
  app_tag = "1.3.0@`+newDigest+`" # autoupdate:image cache/ghcr/example/app
}
`, readRepoFile(t, repoDir, "environments/web/root.hcl"))
	})

	t.Run("should leave a tag no marker names, or a marker that names no image", func(t *testing.T) {
		t.Parallel()

		// given
		content := `locals {
  unmarked  = "1.2.3"
  with_tag  = "1.2.3" # autoupdate:image ghcr.io/example/app:1.0.0
  not_image = "1.2.3" # autoupdate:image https://example.com
  earlier   = { tag = "1.2.3", note = "kept" } # autoupdate:image ghcr.io/example/app
}
`
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app": {"1.2.3", "1.4.0"},
		}}

		// when
		repoDir := applyImageUpdates(t, map[string]string{"stacks/web/main.tf": content}, images,
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Equal(t, content, readRepoFile(t, repoDir, "stacks/web/main.tf"))
	})
}

func TestApplyUpdatesLeavesTheDigestOfATagThatStays(t *testing.T) {
	t.Parallel()

	t.Run("should not re-pin a digest whose tag does not move, whatever the tag now resolves to", func(t *testing.T) {
		t.Parallel()

		// given
		content := `locals {
  app      = "ghcr.io/example/app:1.3.0@` + oldDigest + `"
  postgres = "ghcr.io/example/postgres:pg16@` + oldDigest + `"
  marked   = "1.3.0@` + oldDigest + `" # autoupdate:image ghcr.io/example/api
  bare     = "ghcr.io/example/web:1.2.0"
}
`
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags: map[string][]string{
				"ghcr.io/example/app":      {"1.2.0", "1.3.0"},
				"ghcr.io/example/postgres": {"pg15", "pg16"},
				"ghcr.io/example/api":      {"1.3.0"},
				"ghcr.io/example/web":      {"1.2.0"},
			},
			Digests: map[string]string{
				"ghcr.io/example/app:1.3.0":     newDigest,
				"ghcr.io/example/postgres:pg16": newDigest,
				"ghcr.io/example/api:1.3.0":     thirdDigest,
				"ghcr.io/example/web:1.2.0":     newDigest,
			},
		}

		// when
		repoDir := applyImageUpdates(t, map[string]string{"stacks/web/main.tf": content}, images,
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then -- and no digest is ever added to a pin that has none
		assert.Equal(t, content, readRepoFile(t, repoDir, "stacks/web/main.tf"))
		assert.Empty(t, images.DigestLookups)
	})

	t.Run("should move a marked tag that carries no digest without adding one", func(t *testing.T) {
		t.Parallel()

		// given
		content := `locals { tag = "1.2.0" } # autoupdate:image ghcr.io/example/app` + "\n"
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.0", "1.3.0"}},
			Digests: map[string]string{"ghcr.io/example/app:1.3.0": newDigest},
		}

		// when
		repoDir := applyImageUpdates(t, map[string]string{"stacks/web/main.tf": content}, images,
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Equal(t, `locals { tag = "1.3.0" } # autoupdate:image ghcr.io/example/app`+"\n",
			readRepoFile(t, repoDir, "stacks/web/main.tf"))
		assert.Empty(t, images.DigestLookups)
	})
}
