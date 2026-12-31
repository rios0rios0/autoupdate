package terraform_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const (
	// oldDigest and newDigest are digests of fixture manifests.
	oldDigest = "sha256:" + "1111111111111111111111111111111111111111111111111111111111111111"
	newDigest = "sha256:" + "2222222222222222222222222222222222222222222222222222222222222222"
)

// registryImageLiterals returns the literals of the image pins written in full that deps hold.
func registryImageLiterals(deps []terraform.DepWithContent) []string {
	var literals []string
	for _, dep := range deps {
		if dep.Kind == terraform.DepKindRegistryImage {
			literals = append(literals, terraform.RegistryImageLiteral(dep))
		}
	}
	return literals
}

// scanRepository writes files into a fresh repository and scans it.
func scanRepository(t *testing.T, files map[string]string) []terraform.DepWithContent {
	t.Helper()

	repoDir := t.TempDir()
	for path, content := range files {
		writeRepoFile(t, repoDir, path, content)
	}
	return terraform.LocalScanAllDependencies(terraform.NewUpdaterRepositoryWithImagesForTest(nil), repoDir)
}

// emptyProvider is a provider with no repository and no tag: image references never reach it.
func emptyProvider() *repositorydoubles.SpyProviderRepository {
	return repositorydoubles.NewSpyProviderRepositoryBuilder().BuildSpy()
}

func TestScanFindsImagesPinnedByTheirFullReference(t *testing.T) {
	t.Parallel()

	t.Run("should read a reference written in any attribute of a .tf or an .hcl file", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"modules/app/variables.tf": `variable "proxy_image" {
  default = "quay.io/brancz/kube-rbac-proxy:v0.15.0"
}
`,
			"stacks/web/main.tf": `locals {
  probe = { image = "busybox:1.34" }
}

resource "helm_release" "web" {
  set {
    name  = "image"
    value = "registry.example.com:5000/team/app:1.2.3@` + oldDigest + `"
  }
}
`,
			"environments/web/root.hcl": `inputs = {
  cache_image = "mirror/dockerhub/library/redis:7.2-alpine"
}
`,
		}

		// when
		deps := scanRepository(t, files)

		// then
		assert.ElementsMatch(t, []string{
			"quay.io/brancz/kube-rbac-proxy:v0.15.0",
			"busybox:1.34",
			"registry.example.com:5000/team/app:1.2.3@" + oldDigest,
			"mirror/dockerhub/library/redis:7.2-alpine",
		}, registryImageLiterals(deps))
	})

	t.Run("should read nothing that is not a versioned image reference", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"stacks/web/main.tf": `locals {
  floating    = "ghcr.io/example/app:latest"
  digest_only = "ghcr.io/example/app@` + oldDigest + `"
  bare_digest = "` + oldDigest + `"
  computed    = "${var.registry}/example/app:1.2.3"
  url         = "https://example.com/app:1.2.3"
  action      = "s3:GetObject"
  service     = "queue.messaging:9092"
  window      = "11:00"
  spaced      = "app: 1.2.3"
  policy      = { "app:1.2.3" = "key, not a value" }
}
`,
		}

		// when
		deps := scanRepository(t, files)

		// then
		assert.Empty(t, registryImageLiterals(deps))
	})

	t.Run("should not read the references of tests and examples", func(t *testing.T) {
		t.Parallel()

		// given
		pin := `locals { image = "busybox:1.34" }` + "\n"
		files := map[string]string{
			"modules/app/tests/smoke.tftest.hcl": pin,
			"modules/app/tests/main.tf":          pin,
			"examples/basic/main.tf":             pin,
			"stacks/web/mocks.tfmock.hcl":        pin,
		}

		// when
		deps := scanRepository(t, files)

		// then
		assert.Empty(t, registryImageLiterals(deps))
	})

	t.Run("should leave an image an .hcl file pins by bare name to the organization's own images", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"environments/web/root.hcl": `locals {
  api_image   = "api:1.4.0"
  proxy_image = "quay.io/brancz/kube-rbac-proxy:v0.15.0"
}
`,
		}

		// when
		deps := scanRepository(t, files)

		// then
		assert.Equal(t, []string{"quay.io/brancz/kube-rbac-proxy:v0.15.0"}, registryImageLiterals(deps))
		var own []string
		for _, dep := range deps {
			if dep.Kind == terraform.DepKindImage {
				own = append(own, dep.Dependency.Source+":"+dep.Dependency.CurrentVer)
			}
		}
		assert.Equal(t, []string{"api:1.4.0"}, own)
	})
}

func TestApplyUpdatesMovesImagesPinnedByTheirFullReference(t *testing.T) {
	t.Parallel()

	t.Run("should move each pin to the newest tag of the same shape, editing only the tag", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		content := `variable "proxy_image" {
  default = "quay.io/brancz/kube-rbac-proxy:v0.15.0" # the sidecar
}

locals {
  probe = "busybox:1.34"
  web   = "docker.io/nginxinc/nginx-unprivileged:1.25.4-alpine"
}
`
		writeRepoFile(t, repoDir, "modules/app/main.tf", content)
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"quay.io/brancz/kube-rbac-proxy": {"v0.15.0", "v0.18.1", "0.99.0", "v0.24.0-rc.1"},
			"docker.io/library/busybox":      {"1.34", "1.34.1", "1.35", "latest"},
			"docker.io/nginxinc/nginx-unprivileged": {
				"1.25.4-alpine", "1.26.2-alpine", "1.26.2", "1.26-alpine", "1.27.0-alpine-perl",
			},
		}}
		updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, emptyProvider(), consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.NewReplacer(
			"kube-rbac-proxy:v0.15.0", "kube-rbac-proxy:v0.18.1",
			"busybox:1.34", "busybox:1.35",
			"nginx-unprivileged:1.25.4-alpine", "nginx-unprivileged:1.26.2-alpine",
		).Replace(content), readRepoFile(t, repoDir, "modules/app/main.tf"))
		assert.Contains(
			t,
			result.PRDescription,
			"| kube-rbac-proxy | image | v0.15.0 | v0.18.1 | modules/app/main.tf |",
		)
	})

	t.Run("should read a mirrored reference on the registry it mirrors and keep its prefix", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeRepoFile(t, repoDir, "environments/web/root.hcl", `inputs = {
  redis = "mirror/dockerhub/redis:7.2-alpine"
  app   = "cache/ghcr/example/app:v1.2.0"
}
`)
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/redis": {"7.2-alpine", "7.4-alpine"},
			"ghcr.io/example/app":     {"v1.2.0", "v1.3.0"},
		}}
		updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, emptyProvider(), consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true, ImageMirrors: []entities.ImageMirrorRule{
				{Prefix: "mirror/dockerhub", Registry: "docker.io"},
				{Prefix: "cache/ghcr/", Registry: "ghcr.io"},
			}})

		// then
		require.NoError(t, err)
		assert.Equal(t, `inputs = {
  redis = "mirror/dockerhub/redis:7.4-alpine"
  app   = "cache/ghcr/example/app:v1.3.0"
}
`, readRepoFile(t, repoDir, "environments/web/root.hcl"))
	})

	t.Run("should re-pin the new tag's digest beside it", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeRepoFile(t, repoDir, "stacks/web/main.tf",
			`locals { app = "ghcr.io/example/app:1.2.0@`+oldDigest+`" }`+"\n")
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.0", "1.3.0"}},
			Digests: map[string]string{"ghcr.io/example/app:1.3.0": newDigest},
		}
		updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, emptyProvider(), consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.NoError(t, err)
		assert.Equal(t, `locals { app = "ghcr.io/example/app:1.3.0@`+newDigest+`" }`+"\n",
			readRepoFile(t, repoDir, "stacks/web/main.tf"))
	})
}

func TestPlanUpgradesLeavesUnconfirmedImageReferences(t *testing.T) {
	t.Parallel()

	plan := func(
		t *testing.T, images *repositorydoubles.StubImageRegistryRepository, content string, opts entities.UpdateOptions,
	) ([]terraform.UpgradeTask, []terraform.HeldUpgrade) {
		t.Helper()
		deps := scanRepository(t, map[string]string{"stacks/web/main.tf": content})
		updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)
		return terraform.PlanUpgrades(t.Context(), updater, emptyProvider(), consumerRepo(), deps, opts)
	}
	allowMajors := entities.UpdateOptions{AllowMajorUpdates: true}

	t.Run("should leave a reference whose tag the registry does not hold", func(t *testing.T) {
		t.Parallel()

		// given -- a string shaped like an image that names no image there
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/redis": {"7.4", "8.0"},
		}}

		// when
		upgrades, held := plan(t, images, `locals { endpoint = "redis:6379" }`+"\n", allowMajors)

		// then
		assert.Empty(t, upgrades)
		assert.Empty(t, held)
		assert.Empty(t, images.DigestLookups)
	})

	t.Run("should leave a reference whose registry cannot be asked", func(t *testing.T) {
		t.Parallel()

		// given
		images := &repositorydoubles.StubImageRegistryRepository{
			Errs: map[string]error{"quay.io/example/app": errors.New("unreachable")},
		}

		// when
		upgrades, held := plan(t, images, `locals { app = "quay.io/example/app:1.0.0" }`+"\n", allowMajors)

		// then
		assert.Empty(t, upgrades)
		assert.Empty(t, held)
	})

	t.Run("should leave a digest-pinned reference whose new digest cannot be resolved", func(t *testing.T) {
		t.Parallel()

		// given
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags: map[string][]string{"ghcr.io/example/app": {"1.2.0", "1.3.0"}},
		}

		// when
		upgrades, held := plan(
			t,
			images,
			`locals { app = "ghcr.io/example/app:1.2.0@`+oldDigest+`" }`+"\n",
			allowMajors,
		)

		// then
		assert.Empty(t, upgrades)
		require.Len(t, held, 1)
		assert.Equal(t, "1.3.0", terraform.HeldCandidate(held[0]))
		assert.Contains(t, terraform.HeldDescription(held[0]), "its digest could not be resolved on `ghcr.io`")
	})

	t.Run("should keep a reference on its major when majors are refused", func(t *testing.T) {
		t.Parallel()

		// given
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app": {"1.2.0", "1.2.5", "1.3.0", "2.0.0"},
		}}

		// when
		upgrades, held := plan(t, images, `locals { app = "ghcr.io/example/app:1.2.0" }`+"\n",
			entities.UpdateOptions{AllowMajorUpdates: false})

		// then -- a patch-pinned tag also stays on its minor, as a Dockerfile's does
		require.Len(t, upgrades, 1)
		assert.Equal(t, "1.2.5", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Equal(t, []string{"2.0.0"}, heldCandidates(held))
	})

	t.Run("should honour the hold markers after a reference", func(t *testing.T) {
		t.Parallel()

		// given
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app": {"1.2.0", "1.2.3", "1.3.0", "2.0.0"},
			"ghcr.io/example/api": {"1.2.0", "1.2.3", "1.3.0", "2.0.0"},
		}}
		content := `locals {
  app = "ghcr.io/example/app:1.2.0" # autoupdate:hold
  api = "ghcr.io/example/api:1.2.0" # autoupdate:hold-major
}
`

		// when
		upgrades, held := plan(t, images, content, allowMajors)

		// then -- held on its major, a patch-pinned tag also stays on its minor
		require.Len(t, upgrades, 1)
		assert.Equal(t, "ghcr.io/example/api", terraform.UpgradeTaskImage(upgrades[0]))
		assert.Equal(t, "1.2.3", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.ElementsMatch(t, []string{"2.0.0", "2.0.0"}, heldCandidates(held))
	})

	t.Run("should honour the hold markers after a reference to a dated build", func(t *testing.T) {
		t.Parallel()

		// given
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/cloudnative-pg/postgresql": {
				"18.7-202612210809-standard-trixie", "18.7-202612280809-standard-trixie",
				"19.0-202612210809-standard-trixie",
				"17.9-202612210809-minimal-trixie", "17.9-202612280809-minimal-trixie",
			},
		}}
		content := `locals {
  held  = "ghcr.io/cloudnative-pg/postgresql:17.9-202612210809-minimal-trixie"  # autoupdate:hold
  major = "ghcr.io/cloudnative-pg/postgresql:18.7-202612210809-standard-trixie" # autoupdate:hold-major
}
`

		// when
		upgrades, held := plan(t, images, content, allowMajors)

		// then -- a pin held on its major still takes the rebuild of its version
		require.Len(t, upgrades, 1)
		assert.Equal(t, "18.7-202612280809-standard-trixie", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.ElementsMatch(t, []string{
			"17.9-202612280809-minimal-trixie", "19.0-202612210809-standard-trixie",
		}, heldCandidates(held))
	})
}

func TestApplyRegistryImageUpgrade(t *testing.T) {
	t.Parallel()

	planned := func(t *testing.T, content string) terraform.UpgradeTask {
		t.Helper()
		deps := scanRepository(t, map[string]string{"stacks/web/main.tf": content})
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"docker.io/library/busybox": {"1.9", "1.10"},
		}}
		updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)
		upgrades, _ := terraform.PlanUpgrades(t.Context(), updater, emptyProvider(), consumerRepo(), deps,
			entities.UpdateOptions{AllowMajorUpdates: true})
		require.Len(t, upgrades, 1)
		return upgrades[0]
	}

	t.Run("should find the literal when an earlier edit of its line moved it", func(t *testing.T) {
		t.Parallel()

		// given -- a chart version on the same line grew by one character first
		task := planned(t, `locals { probe = { version = "1.9.0", image = "busybox:1.9" } }`+"\n")
		moved := `locals { probe = { version = "1.10.0", image = "busybox:1.9" } }` + "\n"

		// when
		written := terraform.ApplyRegistryImageUpgrade(moved, task)

		// then
		assert.Equal(t, `locals { probe = { version = "1.10.0", image = "busybox:1.10" } }`+"\n", written)
	})

	t.Run("should leave the file when the literal is not where it was read", func(t *testing.T) {
		t.Parallel()

		// given
		task := planned(t, `locals { probe = "busybox:1.9" }`+"\n")
		changed := `locals { probe = "busybox:1.8", other = "busybox:1.8" }` + "\n"

		// when
		written := terraform.ApplyRegistryImageUpgrade(changed, task)

		// then
		assert.Equal(t, changed, written)
	})
}

func TestPlanUpgradesExplainsAMinorKeptByThePatchPin(t *testing.T) {
	t.Parallel()

	t.Run("should say a newer minor is held because a patch-pinned tag stays on its minor", func(t *testing.T) {
		t.Parallel()

		// given
		deps := scanRepository(t, map[string]string{
			"stacks/web/main.tf": `locals { app = "ghcr.io/example/app:1.2.0" }` + "\n",
		})
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app": {"1.2.0", "1.2.4", "1.3.0"},
		}}
		updater := terraform.NewUpdaterRepositoryWithImagesForTest(images)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, emptyProvider(), consumerRepo(), deps,
			entities.UpdateOptions{AllowMajorUpdates: false})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "1.2.4", terraform.UpgradeTaskNewVersion(upgrades[0]))
		require.Len(t, held, 1)
		assert.Equal(t, "1.3.0", terraform.HeldCandidate(held[0]))
		assert.Contains(t, terraform.HeldDescription(held[0]), "new minor version of a tag pinned to its patch")
	})
}
