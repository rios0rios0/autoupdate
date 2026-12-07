package terraform_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const (
	leafFile     = "environments/platform/root.hcl"
	registryHost = "registry.example.com"
)

// consumerRepo is the repository whose image pins are being upgraded.
func consumerRepo() entities.Repository {
	return entities.Repository{Organization: "example", Project: "infra", Name: "live"}
}

// operatorRepo builds the image the operator pins name.
func operatorRepo() entities.Repository {
	return entities.Repository{Organization: "example", Project: "apps", Name: "queue-operator"}
}

// apiRepo builds the image the api pins name.
func apiRepo() entities.Repository {
	return entities.Repository{Organization: "example", Project: "apps", Name: "api"}
}

// imageDep is an image pin of leafFile.
func imageDep(image, version string) terraform.DepWithContent {
	return terraform.NewDepWithContent(
		entities.Dependency{
			Name:       "container_image",
			Source:     image,
			CurrentVer: version,
			FilePath:   leafFile,
		},
		`container_image = "`+image+`:`+version+`"`,
		terraform.DepKindImage,
	)
}

// registryRule covers leafFile with the given registry.
func registryRule(host string) entities.ImageRegistryRule {
	return entities.ImageRegistryRule{
		Registry:     host,
		Repositories: []string{"example/infra/live"},
		Paths:        []string{"environments/*/root.hcl"},
	}
}

// heldCandidates returns the tags each held upgrade left out, in order.
func heldCandidates(held []terraform.HeldUpgrade) []string {
	candidates := make([]string, 0, len(held))
	for _, h := range held {
		candidates = append(candidates, terraform.HeldCandidate(h))
	}
	return candidates
}

func TestImageCandidates(t *testing.T) {
	t.Parallel()

	t.Run("should order tags mixing three and four parts as numbers, not strings", func(t *testing.T) {
		t.Parallel()

		// given -- the order a provider sorts these into once one of them is not semver
		tags := []string{"0.14.0.3", "0.14.0.2", "0.1.4", "0.1.3", "0.1.10"}

		// when
		candidates := terraform.ImageCandidates("0.1.4", tags)

		// then
		assert.Equal(t, []string{"0.14.0.3", "0.14.0.2", "0.1.10"}, candidates)
	})

	t.Run("should never offer a pre-release, a suffixed tag or a word", func(t *testing.T) {
		t.Parallel()

		// given
		tags := []string{"1.3.0-rc.1", "1.2.1-alpine", "latest", "1.2.1"}

		// when
		candidates := terraform.ImageCandidates("1.2.0", tags)

		// then
		assert.Equal(t, []string{"1.2.1"}, candidates)
	})

	t.Run("should offer nothing for a pin that is not a plain version", func(t *testing.T) {
		t.Parallel()

		// when
		candidates := terraform.ImageCandidates("1.2.0-alpine", []string{"1.3.0"})

		// then
		assert.Empty(t, candidates)
	})
}

func TestPlanUpgradesForImages(t *testing.T) {
	t.Parallel()

	t.Run("should move a pin to a newer tag written with more parts than the pin", func(t *testing.T) {
		t.Parallel()

		// given -- an image that started appending a build number to the version it follows
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{operatorRepo()}).
			WithTags([]string{"0.14.0.3", "0.14.0.2", "0.1.4", "0.1.3"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(&repositorydoubles.StubImageRegistryRepository{})

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("queue-operator", "0.1.4")},
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "0.14.0.3", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Empty(t, held)
	})

	t.Run("should move a pin to a new major when majors are allowed", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"2.1.0", "2.0.0", "1.9.0"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.9.0")},
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "2.1.0", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Empty(t, held)
	})

	t.Run("should hold a new major when majors are refused and move within the pin's major", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"2.1.0", "2.0.0", "1.10.0", "1.9.0"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.9.0")},
			entities.UpdateOptions{AllowMajorUpdates: false})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "1.10.0", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Equal(t, []string{"2.1.0"}, heldCandidates(held))
		assert.Contains(t, terraform.HeldDescription(held[0]), "`allow_major_updates` is off")
	})

	t.Run("should pass over a tag the registry lacks for the next one and report it", func(t *testing.T) {
		t.Parallel()

		// given -- the newest release was tagged, but its image was never pushed
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{operatorRepo()}).
			WithTags([]string{"0.14.0.3", "0.14.0.2", "0.1.4"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			registryHost + "/queue-operator": {"0.1.4", "0.14.0.1", "0.14.0.2"},
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("queue-operator", "0.1.4")},
			entities.UpdateOptions{
				AllowMajorUpdates: true,
				ImageRegistries:   []entities.ImageRegistryRule{registryRule(registryHost)},
			})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "0.14.0.2", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Equal(t, []string{"0.14.0.3"}, heldCandidates(held))
		assert.Contains(t, terraform.HeldDescription(held[0]), "does not hold it")
	})

	t.Run("should move to the newest tag the registry holds", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.3.0", "1.2.0", "1.1.0"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			registryHost + "/team/api": {"1.1.0", "1.2.0"},
		}}
		rule := registryRule(registryHost)
		rule.Namespace = "team"
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.1.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{rule}})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "1.2.0", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Equal(t, []string{"1.3.0"}, heldCandidates(held))
	})

	t.Run("should leave the pin alone when the registry cannot be asked", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Errs: map[string]error{
			registryHost + "/api": errors.New("fixture outage"),
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.1.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{registryRule(registryHost)}})

		// then -- an outage is not an answer, so nothing below it is pinned either
		assert.Empty(t, upgrades)
		require.Len(t, held, 1)
		assert.Contains(t, terraform.HeldDescription(held[0]), "could not be asked")
	})

	t.Run("should leave the pin alone when no registry client exists", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.1.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{registryRule(registryHost)}})

		// then
		assert.Empty(t, upgrades)
		assert.Len(t, held, 1)
	})

	t.Run("should require every registry the file pulls from to hold the tag", func(t *testing.T) {
		t.Parallel()

		// given -- one file pinning the images of two environments, each with its registry
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"dev.example.com/api":  {"1.1.0", "1.2.0"},
			"prod.example.com/api": {"1.1.0"},
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.1.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{
				registryRule("dev.example.com"), registryRule("prod.example.com"),
			}})

		// then
		assert.Empty(t, upgrades)
		require.Len(t, held, 1)
		assert.Contains(t, terraform.HeldDescription(held[0]), "prod.example.com")
	})

	t.Run("should not ask a registry about a file no rule covers", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{}
		rule := registryRule(registryHost)
		rule.Paths = []string{"environments/prod/**"}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.1.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{rule}})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "1.2.0", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Empty(t, held)
		assert.Empty(t, images.Lookups)
	})

	t.Run("should ask a registry once for an image pinned in several places", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			registryHost + "/api": {"1.1.0", "1.2.0"},
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		upgrades, _ := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("api", "1.1.0"), imageDep("api", "1.0.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{registryRule(registryHost)}})

		// then
		assert.Len(t, upgrades, 2)
		assert.Equal(t, []string{registryHost + "/api"}, images.Lookups)
		assert.Len(t, provider.DiscoveredOrgs, 1, "the organization is listed once per scan")
	})
}

func TestPlanUpgradesResolvesTheImageRepository(t *testing.T) {
	t.Parallel()

	chart := entities.Repository{Organization: "example", Project: "charts", Name: "cache-operator"}
	image := entities.Repository{Organization: "example", Project: "apps", Name: "cache-operator"}
	fork := entities.Repository{Organization: "example", Project: "forks", Name: "cache-operator"}

	t.Run("should version an image by the repository that builds it, not a same-named chart", func(t *testing.T) {
		t.Parallel()

		// given -- the chart is listed first, as the provider happens to list it
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{chart, image}).
			WithTagsByRepository(map[string][]string{
				entities.RepoKey(chart): {"0.3.0", "0.2.16"},
				entities.RepoKey(image): {"0.0.4", "0.0.3"},
			}).
			WithExistingFilesByRepository(map[string]map[string]bool{
				entities.RepoKey(chart): {"Chart.yaml": true},
				entities.RepoKey(image): {"Dockerfile": true},
			}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("cache-operator", "0.0.3")},
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "0.0.4", terraform.UpgradeTaskNewVersion(upgrades[0]))
		assert.Empty(t, held)
	})

	t.Run("should leave a pin alone when only a chart is named like the image", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{chart}).
			WithTags([]string{"0.3.0", "0.2.16"}).
			WithExistingFilesByRepository(map[string]map[string]bool{
				entities.RepoKey(chart): {"Chart.yaml": true},
			}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("cache-operator", "0.0.3")},
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		assert.Empty(t, upgrades)
		assert.Empty(t, held)
	})

	t.Run("should leave a pin alone when several repositories build the image", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{image, fork}).
			WithTags([]string{"0.0.5", "0.0.4"}).
			WithExistingFilesByRepository(map[string]map[string]bool{
				entities.RepoKey(image): {"Dockerfile": true},
				entities.RepoKey(fork):  {"Containerfile": true},
			}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, _ := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("cache-operator", "0.0.4")},
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then -- a guess between them would version the pin by whichever is listed first
		assert.Empty(t, upgrades)
	})

	t.Run("should keep taking a module's first same-named repository", func(t *testing.T) {
		t.Parallel()

		// given -- modules name their repository by URL and are left exactly as they were
		module := entities.Repository{Organization: "example", Project: "modules", Name: "network"}
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{module}).
			WithTags([]string{"v2.0.0", "v1.0.0"}).
			WithExistingFilesByRepository(map[string]map[string]bool{
				entities.RepoKey(module): {"Chart.yaml": true},
			}).
			BuildSpy()
		dep := terraform.NewDepWithContent(entities.Dependency{
			Name:       "network",
			Source:     "git::https://example.com/modules/network",
			CurrentVer: "v1.0.0",
			FilePath:   "main.tf",
		}, "", terraform.DepKindModule)
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		upgrades, _ := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{dep}, entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "v2.0.0", terraform.UpgradeTaskNewVersion(upgrades[0]))
	})
}

func TestGeneratePRDescriptionWithHeld(t *testing.T) {
	t.Parallel()

	t.Run("should list the newer tags it leaves out and why", func(t *testing.T) {
		t.Parallel()

		// given -- majors refused, and the newest release of the pin's major never pushed
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{operatorRepo()}).
			WithTags([]string{"2.0.0", "1.3.0", "1.2.0", "1.1.0"}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			registryHost + "/queue-operator": {"1.1.0", "1.2.0", "2.0.0"},
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)
		_, held := terraform.PlanUpgrades(t.Context(), updater, provider, consumerRepo(),
			[]terraform.DepWithContent{imageDep("queue-operator", "1.1.0")},
			entities.UpdateOptions{ImageRegistries: []entities.ImageRegistryRule{registryRule(registryHost)}})

		// when
		description := terraform.GeneratePRDescriptionWithHeld(nil, held)

		// then
		assert.Contains(t, description, "### Not applied")
		assert.Contains(t, description,
			"| `queue-operator` | "+leafFile+" | `1.1.0` | `2.0.0` | it is a new major version, "+
				"and `allow_major_updates` is off |")
		assert.Contains(t, description,
			"| `queue-operator` | "+leafFile+" | `1.1.0` | `1.3.0` | `"+registryHost+"` does not hold it |")
	})

	t.Run("should add nothing when no newer tag was left out", func(t *testing.T) {
		t.Parallel()

		// when
		description := terraform.GeneratePRDescriptionWithHeld(nil, nil)

		// then
		assert.NotContains(t, description, "Not applied")
	})
}

func TestApplyUpdatesHoldsImagePins(t *testing.T) {
	t.Parallel()

	t.Run("should write the upgrades the registry allows and list the tags it leaves out", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		leaf := writeLeafFile(t, repoDir, `locals {
  api_image       = "api:1.1.0"
  queue_operator_image = "queue-operator:0.1.4"
}
`)
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo(), operatorRepo()}).
			WithTagsByRepository(map[string][]string{
				entities.RepoKey(apiRepo()):      {"1.3.0", "1.2.0", "1.1.0"},
				entities.RepoKey(operatorRepo()): {"0.14.0.3", "0.14.0.2", "0.1.4"},
			}).
			BuildSpy()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			registryHost + "/api":            {"1.1.0", "1.2.0"},
			registryHost + "/queue-operator": {"0.1.4", "0.14.0.2"},
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, provider, consumerRepo(), entities.UpdateOptions{
			AllowMajorUpdates: true,
			ImageRegistries:   []entities.ImageRegistryRule{registryRule(registryHost)},
		})

		// then
		require.NoError(t, err)
		written := readLeafFile(t, leaf)
		assert.Contains(t, written, `api_image       = "api:1.2.0"`)
		assert.Contains(t, written, `queue_operator_image = "queue-operator:0.14.0.2"`)
		assert.Contains(t, result.PRDescription, "| `api` | "+leafFile+" | `1.1.0` | `1.3.0` |")
		assert.Contains(t, result.PRDescription, "| `queue-operator` | "+leafFile+" | `0.1.4` | `0.14.0.3` |")
	})

	t.Run("should move a three-part pin to a four-part release when no registry is named", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		leaf := writeLeafFile(t, repoDir, `queue_operator_image = "queue-operator:0.1.4"`+"\n")
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{operatorRepo()}).
			WithTags([]string{"0.14.0.3", "0.1.4"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, provider, consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.NoError(t, err)
		assert.Equal(t, `queue_operator_image = "queue-operator:0.14.0.3"`+"\n", readLeafFile(t, leaf))
		assert.NotContains(t, result.PRDescription, "Not applied")
	})
}

func TestApplyUpdatesSkipsImagePinsThatDeployNothing(t *testing.T) {
	t.Parallel()

	t.Run("should leave the pins of test files and examples alone when it moves the deployed one", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		pin := `api_image = "api:1.1.0"` + "\n"
		skipped := []string{
			"stacks/x/tests/foo.tftest.hcl",
			"main.tftest.hcl",
			"testing/aws/main.tfmock.hcl",
			"examples/basic/terragrunt.hcl",
		}
		for _, path := range skipped {
			writeRepoFile(t, repoDir, path, pin)
		}
		writeRepoFile(t, repoDir, "environments/dev/terragrunt.hcl", pin)
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, provider, consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.NoError(t, err)
		assert.Equal(t, `api_image = "api:1.2.0"`+"\n", readRepoFile(t, repoDir, "environments/dev/terragrunt.hcl"))
		for _, path := range skipped {
			assert.Equal(t, pin, readRepoFile(t, repoDir, path), path)
			assert.NotContains(t, result.PRDescription, path)
		}
	})

	t.Run("should find nothing to upgrade when only test files pin the image", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		pin := `api_image = "api:1.1.0"` + "\n"
		writeRepoFile(t, repoDir, "stacks/x/tests/foo.tftest.hcl", pin)
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo()}).
			WithTags([]string{"1.2.0", "1.1.0"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, provider, consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Equal(t, pin, readRepoFile(t, repoDir, "stacks/x/tests/foo.tftest.hcl"))
	})
}

func TestApplyUpdatesHonoursImageHoldMarkers(t *testing.T) {
	t.Parallel()

	// workerRepo builds the image the worker pins name; its pin moves in every case, so a
	// run that holds the api pin still has something to apply.
	workerRepo := entities.Repository{Organization: "example", Project: "apps", Name: "worker"}
	newProvider := func(apiTags ...string) *repositorydoubles.SpyProviderRepository {
		return repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{apiRepo(), workerRepo}).
			WithTagsByRepository(map[string][]string{
				entities.RepoKey(apiRepo()):  apiTags,
				entities.RepoKey(workerRepo): {"1.1.0", "1.0.0"},
			}).
			BuildSpy()
	}
	const workerPin = `worker_image = "worker:1.0.0"` + "\n"
	const workerMoved = `worker_image = "worker:1.1.0"` + "\n"

	t.Run("should keep a pin and list it under Not applied when the hold comment marks it", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		held := `api_image = "api:1.1.0" # autoupdate:hold -- 1.2 needs a migration first` + "\n"
		leaf := writeLeafFile(t, repoDir, held+workerPin)
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			registryHost + "/worker": {"1.0.0", "1.1.0"},
		}}
		updater := terraform.NewUpdaterRepositoryForTest(images)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, newProvider("1.3.0", "1.2.0", "1.1.0"),
			consumerRepo(), entities.UpdateOptions{
				AllowMajorUpdates: true,
				ImageRegistries:   []entities.ImageRegistryRule{registryRule(registryHost)},
			})

		// then -- the held pin is not even looked up in the registry
		require.NoError(t, err)
		assert.Equal(t, held+workerMoved, readLeafFile(t, leaf))
		assert.Contains(t, result.PRDescription,
			"| `api` | "+leafFile+" | `1.1.0` | `1.3.0` | an `autoupdate:hold` comment holds it |")
		assert.Equal(t, []string{registryHost + "/worker"}, images.Lookups)
	})

	t.Run("should move a pin within its major and name the major hold when a newer major exists", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		marked := `api_image = "api:1.9.0" # autoupdate:hold-major -- 2.x changes the API` + "\n"
		leaf := writeLeafFile(t, repoDir, marked+workerPin)
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, newProvider("2.1.0", "2.0.0", "1.10.0", "1.9.0"),
			consumerRepo(), entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(marked, "api:1.9.0", "api:1.10.0", 1)+workerMoved, readLeafFile(t, leaf))
		assert.Contains(t, result.PRDescription,
			"| `api` | "+leafFile+" | `1.9.0` | `2.1.0` | held on its major by `autoupdate:hold-major` |")
		assert.NotContains(t, result.PRDescription, "`allow_major_updates` is off")
	})

	t.Run("should name the major hold even when the run refuses majors too", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		marked := `api_image = "api:1.9.0" // autoupdate:hold-major` + "\n"
		writeLeafFile(t, repoDir, marked+workerPin)
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, newProvider("2.1.0", "1.10.0", "1.9.0"),
			consumerRepo(), entities.UpdateOptions{AllowMajorUpdates: false})

		// then
		require.NoError(t, err)
		assert.Contains(t, result.PRDescription,
			"| `api` | "+leafFile+" | `1.9.0` | `2.1.0` | held on its major by `autoupdate:hold-major` |")
		assert.NotContains(t, result.PRDescription, "`allow_major_updates` is off")
	})

	for _, markers := range []string{
		"# autoupdate:hold-major # autoupdate:hold",
		"/* autoupdate:hold */ # autoupdate:hold-major",
	} {
		t.Run("should let the hold comment win when both markers share a line: "+markers, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			held := `api_image = "api:1.9.0" ` + markers + "\n"
			leaf := writeLeafFile(t, repoDir, held+workerPin)
			updater := terraform.NewUpdaterRepositoryForTest(nil)

			// when
			result, err := updater.ApplyUpdates(t.Context(), repoDir, newProvider("2.1.0", "1.10.0", "1.9.0"),
				consumerRepo(), entities.UpdateOptions{AllowMajorUpdates: true})

			// then
			require.NoError(t, err)
			assert.Equal(t, held+workerMoved, readLeafFile(t, leaf))
			assert.Contains(t, result.PRDescription,
				"| `api` | "+leafFile+" | `1.9.0` | `2.1.0` | an `autoupdate:hold` comment holds it |")
		})
	}

	t.Run("should move the unmarked pin and keep the held one when both pin the same tag", func(t *testing.T) {
		t.Parallel()

		// given -- the held pin comes first, where a search for the tag would find it
		repoDir := t.TempDir()
		held := `api_image = "api:1.1.0" # autoupdate:hold` + "\n"
		leaf := writeLeafFile(t, repoDir, held+`api_canary_image = "api:1.1.0"`+"\n")
		updater := terraform.NewUpdaterRepositoryForTest(nil)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, newProvider("1.2.0", "1.1.0"),
			consumerRepo(), entities.UpdateOptions{AllowMajorUpdates: true})

		// then
		require.NoError(t, err)
		assert.Equal(t, held+`api_canary_image = "api:1.2.0"`+"\n", readLeafFile(t, leaf))
	})
}

// writeRepoFile writes the file at the slash-separated path under repoDir.
func writeRepoFile(t *testing.T, repoDir, path, content string) {
	t.Helper()

	file := filepath.Join(repoDir, filepath.FromSlash(path))
	// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
}

// readRepoFile returns what the file at the slash-separated path under repoDir holds now.
func readRepoFile(t *testing.T, repoDir, path string) string {
	t.Helper()

	written, err := os.ReadFile(filepath.Join(repoDir, filepath.FromSlash(path)))
	require.NoError(t, err)

	return string(written)
}

// writeLeafFile writes leafFile under repoDir and returns its path.
func writeLeafFile(t *testing.T, repoDir, content string) string {
	t.Helper()

	leaf := filepath.Join(repoDir, filepath.FromSlash(leafFile))
	// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
	require.NoError(t, os.MkdirAll(filepath.Dir(leaf), 0o700))
	require.NoError(t, os.WriteFile(leaf, []byte(content), 0o600))

	return leaf
}

// readLeafFile returns what leaf holds now.
func readLeafFile(t *testing.T, leaf string) string {
	t.Helper()

	written, err := os.ReadFile(leaf)
	require.NoError(t, err)

	return string(written)
}
