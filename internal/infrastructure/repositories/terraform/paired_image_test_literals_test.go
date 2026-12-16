package terraform_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

func TestApplyUpdatesMovesPairedImageTestLiterals(t *testing.T) {
	t.Parallel()

	t.Run("should move the identical literal in the module's tests with the image default", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"modules/app/variables.tf": `variable "probe_image" {
  default = "busybox:1.34"
}
`,
			"modules/app/tests/defaults.tftest.hcl": `run "defaults" {
  assert {
    condition     = var.probe_image == "busybox:1.34"
    error_message = "busybox:1.34 is the default"
  }
}
`,
		}
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/busybox": {"1.34", "1.35"},
		}}

		// when
		repoDir := applyImageUpdates(t, files, images, entities.UpdateOptions{AllowMajorUpdates: true})

		// then -- only the quoted literal moves, never the text that mentions it
		assert.Equal(t, `run "defaults" {
  assert {
    condition     = var.probe_image == "busybox:1.35"
    error_message = "busybox:1.34 is the default"
  }
}
`, readRepoFile(t, repoDir, "modules/app/tests/defaults.tftest.hcl"))
	})

	t.Run("should move the tag and the digest of a digest-pinned literal together", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"modules/app/variables.tf": `variable "app_image" {
  default = "ghcr.io/example/app:1.2.0@` + oldDigest + `"
}
`,
			"modules/app/tests/defaults.tftest.hcl": `run "defaults" {
  assert {
    condition     = var.app_image == "ghcr.io/example/app:1.2.0@` + oldDigest + `"
    error_message = "wrong image"
  }
}
`,
		}
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.0", "1.3.0"}},
			Digests: map[string]string{"ghcr.io/example/app:1.3.0": newDigest},
		}

		// when
		repoDir := applyImageUpdates(t, files, images, entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Contains(t, readRepoFile(t, repoDir, "modules/app/tests/defaults.tftest.hcl"),
			`var.app_image == "ghcr.io/example/app:1.3.0@`+newDigest+`"`)
	})

	t.Run("should keep the mirror prefix of a literal moved under it", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"modules/app/variables.tf": `variable "cache_image" {
  default = "mirror/dockerhub/library/redis:7.2-alpine"
}
`,
			"modules/app/tests/defaults.tftest.hcl": `run "defaults" {
  assert {
    condition     = var.cache_image == "mirror/dockerhub/library/redis:7.2-alpine"
    error_message = "wrong image"
  }
}
`,
		}
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/redis": {"7.2-alpine", "7.4-alpine"},
		}}

		// when
		repoDir := applyImageUpdates(t, files, images, entities.UpdateOptions{
			AllowMajorUpdates: true,
			ImageMirrors:      []entities.ImageMirrorRule{{Prefix: "mirror/dockerhub", Registry: "docker.io"}},
		})

		// then
		assert.Contains(t, readRepoFile(t, repoDir, "modules/app/tests/defaults.tftest.hcl"),
			`var.cache_image == "mirror/dockerhub/library/redis:7.4-alpine"`)
	})
}

func TestApplyUpdatesLeavesUnpairedImageTestLiterals(t *testing.T) {
	t.Parallel()

	t.Run("should leave a literal that differs from the pin", func(t *testing.T) {
		t.Parallel()

		// given -- the same image on another tag, the tag alone, and the name with no tag
		tests := `run "overrides" {
  variables {
    probe_image = "busybox:1.33"
  }
  assert {
    condition     = endswith(var.probe_image, "1.34") && startswith(var.probe_image, "busybox")
    error_message = "wrong image"
  }
}
`
		files := map[string]string{
			"modules/app/variables.tf":               `variable "probe_image" { default = "busybox:1.34" }` + "\n",
			"modules/app/tests/overrides.tftest.hcl": tests,
		}
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/busybox": {"1.33", "1.34", "1.35"},
		}}

		// when
		repoDir := applyImageUpdates(t, files, images, entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Equal(t, `variable "probe_image" { default = "busybox:1.35" }`+"\n",
			readRepoFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, tests, readRepoFile(t, repoDir, "modules/app/tests/overrides.tftest.hcl"))
	})

	t.Run("should leave the test literal of a digest-pinned pin whose tag stays", func(t *testing.T) {
		t.Parallel()

		// given -- the registry now serves another image under the same tag
		module := `variable "app_image" { default = "ghcr.io/example/app:1.3.0@` + oldDigest + `" }` + "\n"
		tests := `run "defaults" {
  assert {
    condition     = var.app_image == "ghcr.io/example/app:1.3.0@` + oldDigest + `"
    error_message = "wrong image"
  }
}
`
		files := map[string]string{
			"modules/app/variables.tf":              module,
			"modules/app/tests/defaults.tftest.hcl": tests,
		}
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.0", "1.3.0"}},
			Digests: map[string]string{"ghcr.io/example/app:1.3.0": newDigest},
		}

		// when
		repoDir := applyImageUpdates(t, files, images, entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Equal(t, module, readRepoFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, tests, readRepoFile(t, repoDir, "modules/app/tests/defaults.tftest.hcl"))
		assert.Empty(t, images.DigestLookups)
	})

	t.Run("should leave a literal another pin of the module holds and keeps", func(t *testing.T) {
		t.Parallel()

		// given -- the second default is held where it is
		tests := `run "defaults" {
  assert {
    condition     = var.probe_image == "busybox:1.34"
    error_message = "wrong image"
  }
}
`
		files := map[string]string{
			"modules/app/variables.tf": `variable "probe_image" { default = "busybox:1.34" }
variable "init_image" { default = "busybox:1.34" } # autoupdate:hold
`,
			"modules/app/tests/defaults.tftest.hcl": tests,
		}
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/busybox": {"1.34", "1.35"},
		}}

		// when
		repoDir := applyImageUpdates(t, files, images, entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Equal(t, tests, readRepoFile(t, repoDir, "modules/app/tests/defaults.tftest.hcl"))
	})
}
