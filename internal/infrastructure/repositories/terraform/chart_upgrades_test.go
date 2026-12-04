package terraform_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/helmchart"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const chartRepository = "https://charts.example.com"

// writeRepository writes files, by path relative to the root, into a new repository.
func writeRepository(t *testing.T, files map[string]string) string {
	t.Helper()
	repoDir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(repoDir, filepath.FromSlash(name))
		// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return repoDir
}

// readRepositoryFile returns what a file of the repository holds.
func readRepositoryFile(t *testing.T, repoDir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoDir, filepath.FromSlash(name)))
	require.NoError(t, err)
	return string(data)
}

// helmRelease renders a helm_release of the given chart, version expression included.
func helmRelease(name, repository, chart, version string) string {
	return `resource "helm_release" "` + name + `" {
  name       = "` + name + `"
  repository = ` + repository + `
  chart      = ` + chart + `
  version    = ` + version + `
}
`
}

// publishing returns a chart index where chartRepository publishes the given charts.
func publishing(charts map[string][]entities.ChartVersion) *repositorydoubles.StubChartIndexRepository {
	return &repositorydoubles.StubChartIndexRepository{
		Charts: map[string]map[string][]entities.ChartVersion{chartRepository: charts},
	}
}

// versions lists chart versions deploying no known application version.
func versions(names ...string) []entities.ChartVersion {
	listed := make([]entities.ChartVersion, 0, len(names))
	for _, name := range names {
		listed = append(listed, entities.ChartVersion{Version: name})
	}
	return listed
}

// noModuleSources is a provider for repositories whose modules come from nowhere it knows.
func noModuleSources() *repositorydoubles.SpyProviderRepository {
	return repositorydoubles.NewSpyProviderRepositoryBuilder().BuildSpy()
}

// withMajors returns the options of a run that may, or may not, cross a major version.
func withMajors(allowed bool) entities.UpdateOptions {
	//nolint:exhaustruct // only the major setting matters to these runs
	return entities.UpdateOptions{AllowMajorUpdates: allowed}
}

func TestApplyUpdatesMovesChartPins(t *testing.T) {
	t.Parallel()

	t.Run("should move a version written in the release", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{
			"main.tf": helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": {
			{Version: "1.2.0", AppVersion: "2.0.0"},
			{Version: "1.3.0", AppVersion: "2.1.0"},
		}})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t,
			helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `"1.3.0"`),
			readRepositoryFile(t, repoDir, "main.tf"))
		assert.Equal(t, "chore(deps): updated `example-chart` to `1.3.0`", result.PRTitle)
		assert.Equal(t, "chore/upgrade-example-chart-1.3.0", result.BranchName)
		assert.Contains(t, result.PRDescription, "This PR upgrades the following Helm charts:")
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | main.tf | `1.2.0` → `1.3.0` | `2.0.0` → `2.1.0` |",
		)
		assert.Equal(t, []string{chartRepository + " example-chart"}, index.Lookups)
	})

	t.Run(
		"should move the default of the variable the release reads, wherever the module declares it",
		func(t *testing.T) {
			t.Parallel()

			// given
			variables := `variable "chart_version" {
  description = "Version of the chart to install."
  type        = string
  default     = "1.2.0"
}
`
			release := helmRelease("app", `"https://charts.example.com"`, `local.chart_name`, `var.chart_version`) + `
locals {
  chart_name = "example-chart"
}
`
			repoDir := writeRepository(t, map[string]string{
				"modules/app/main.tf":      release,
				"modules/app/variables.tf": variables,
			})
			index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			result, err := updater.ApplyUpdates(
				t.Context(),
				repoDir,
				noModuleSources(),
				consumerRepo(),
				withMajors(true),
			)

			// then
			require.NoError(t, err)
			assert.Equal(t, release, readRepositoryFile(t, repoDir, "modules/app/main.tf"))
			assert.Equal(t, strings.Replace(variables, `"1.2.0"`, `"1.3.0"`, 1),
				readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
			assert.Contains(t, result.PRDescription,
				"| `example-chart` | modules/app/variables.tf (`var.chart_version`) | `1.2.0` → `1.3.0` | — |")
		},
	)

	t.Run("should move each version of a file at its own position", func(t *testing.T) {
		t.Parallel()

		// given: two charts pinned at the same version, a version growing longer, and a module
		// tag growing longer ahead of them all
		module := `module "network" {
  source = "git::https://github.com/example/vpc?ref=1.0.0"
}

`
		growing := helmRelease("first", `"https://charts.example.com"`, `"example-chart"`, `"9.9.9"`)
		moving := helmRelease("second", `"https://charts.example.com"`, `"other-chart"`, `"1.0.0"`)
		staying := helmRelease("third", `"https://charts.example.com"`, `"stable-chart"`, `"1.0.0"`)
		repoDir := writeRepository(t, map[string]string{"main.tf": module + growing + "\n" + staying + "\n" + moving})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("9.9.9", "10.0.0"),
			"other-chart":   versions("1.0.0", "1.0.1"),
			"stable-chart":  versions("1.0.0"),
		})
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithRepositories([]entities.Repository{{Organization: "example", Project: "modules", Name: "vpc"}}).
			WithTags([]string{"1.10.0", "1.0.0"}).
			BuildSpy()
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, provider, consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t,
			strings.Replace(module, "?ref=1.0.0", "?ref=1.10.0", 1)+
				strings.Replace(growing, `"9.9.9"`, `"10.0.0"`, 1)+"\n"+
				staying+"\n"+
				strings.Replace(moving, `"1.0.0"`, `"1.0.1"`, 1),
			readRepositoryFile(t, repoDir, "main.tf"))
	})

	t.Run("should stay on the pin's major when majors are not allowed, and list the newer one", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{
			"main.tf": helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("2.1.0", "1.2.0", "2.0.0", "1.4.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(false))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), `version    = "1.4.0"`)
		assert.Contains(t, result.PRDescription, "### Not applied\n\n"+
			"These chart pins have a newer version that this pull request leaves out, or could not be checked:\n")
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | main.tf | `1.2.0` | `2.1.0` | it is on another major, and `allow_major_updates` is off |",
		)
	})

	t.Run("should cross a major when majors are allowed", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{
			"main.tf": helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("2.1.0", "1.2.0", "2.0.0", "1.4.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), `version    = "2.1.0"`)
		assert.NotContains(t, result.PRDescription, "Not applied")
	})

	t.Run("should pass over a pre-release unless the pin is one", func(t *testing.T) {
		t.Parallel()

		// given
		stable := helmRelease("stable", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`)
		preview := helmRelease("preview", `"https://charts.example.com"`, `"preview-chart"`, `"2.0.0-beta.1"`)
		repoDir := writeRepository(t, map[string]string{"main.tf": stable + "\n" + preview})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.3.0-rc.1", "1.2.1", "1.2.0"),
			"preview-chart": versions("2.0.0-beta.2", "2.0.0-beta.1", "1.9.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t,
			strings.Replace(stable, `"1.2.0"`, `"1.2.1"`, 1)+"\n"+
				strings.Replace(preview, `"2.0.0-beta.1"`, `"2.0.0-beta.2"`, 1),
			readRepositoryFile(t, repoDir, "main.tf"))
	})

	t.Run("should hold a pin carrying the hold comment, and say what it holds back", func(t *testing.T) {
		t.Parallel()

		// given
		held := strings.Replace(
			helmRelease("held", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`),
			`"1.2.0"`, `"1.2.0" # autoupdate:hold`, 1)
		moving := helmRelease("moving", `"https://charts.example.com"`, `"other-chart"`, `"1.0.0"`)
		viaVariable := helmRelease("via-variable", `"https://charts.example.com"`, `"third-chart"`, `var.third_version`)
		variables := `variable "third_version" {
  default = "3.0.0" // autoupdate:hold
}
`
		repoDir := writeRepository(t, map[string]string{
			"main.tf":      held + "\n" + moving + "\n" + viaVariable,
			"variables.tf": variables,
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.2.0", "1.3.0"),
			"other-chart":   versions("1.0.0", "1.1.0"),
			"third-chart":   versions("3.0.0", "3.1.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, held+"\n"+strings.Replace(moving, `"1.0.0"`, `"1.1.0"`, 1)+"\n"+viaVariable,
			readRepositoryFile(t, repoDir, "main.tf"))
		assert.Equal(t, variables, readRepositoryFile(t, repoDir, "variables.tf"))
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | main.tf | `1.2.0` | `1.3.0` | an `autoupdate:hold` comment holds it |")
		assert.Contains(
			t,
			result.PRDescription,
			"| `third-chart` | variables.tf (`var.third_version`) | `3.0.0` | `3.1.0` | an `autoupdate:hold` comment holds it |",
		)
	})

	t.Run("should hold a variable's default from the line of a release reading it", func(t *testing.T) {
		t.Parallel()

		// given
		release := strings.Replace(
			helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `var.chart_version`),
			`var.chart_version`, `var.chart_version # autoupdate:hold`, 1)
		repoDir := writeRepository(t, map[string]string{
			"main.tf":      release,
			"variables.tf": "variable \"chart_version\" {\n  default = \"1.2.0\"\n}\n",
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
	})

	t.Run("should leave the pin alone and say so when the repository does not publish the chart", func(t *testing.T) {
		t.Parallel()

		// given
		missing := helmRelease("missing", `"https://charts.example.com"`, `"retired-chart"`, `"1.0.0"`)
		moving := helmRelease("moving", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`)
		repoDir := writeRepository(t, map[string]string{"main.tf": missing + "\n" + moving})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), missing)
		assert.Contains(t, result.PRDescription,
			"| `retired-chart` | main.tf | `1.0.0` | — | `https://charts.example.com` does not publish it |")
	})
}

func TestApplyUpdatesHoldsChartPinsOnTheirMajor(t *testing.T) {
	t.Parallel()

	heldOnMajor := strings.Replace(
		helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`),
		`"1.2.0"`, `"1.2.0" # autoupdate:hold-major`, 1)
	majors := map[string][]entities.ChartVersion{"example-chart": versions("2.1.0", "1.2.0", "2.0.0", "1.4.0")}
	heldRow := "| `example-chart` | main.tf | `1.2.0` | `2.1.0` | held on its major by `autoupdate:hold-major` |"

	t.Run("should move a pin within its major and list the newer major it holds back", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{"main.tf": heldOnMajor})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(majors))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(
			t,
			strings.Replace(heldOnMajor, `"1.2.0"`, `"1.4.0"`, 1),
			readRepositoryFile(t, repoDir, "main.tf"),
		)
		assert.Contains(t, result.PRDescription, "| `example-chart` | main.tf | `1.2.0` → `1.4.0` | — |")
		assert.Contains(t, result.PRDescription, "### Not applied")
		assert.Contains(t, result.PRDescription, heldRow)
	})

	t.Run("should list the newer major once when the run refuses majors as well", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{"main.tf": heldOnMajor})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(majors))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(false))

		// then
		require.NoError(t, err)
		assert.Equal(
			t,
			strings.Replace(heldOnMajor, `"1.2.0"`, `"1.4.0"`, 1),
			readRepositoryFile(t, repoDir, "main.tf"),
		)
		assert.Contains(t, result.PRDescription, heldRow)
		assert.Equal(t, 1, strings.Count(result.PRDescription, "`2.1.0`"))
		assert.NotContains(t, result.PRDescription, "`allow_major_updates` is off")
	})

	t.Run("should keep a whole chain on its major from the marker on one of its lines", func(t *testing.T) {
		t.Parallel()

		// given
		marked := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0" # autoupdate:hold-major`)
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.2.0"`),
			"stacks/a/main.tf":         moduleCallTo("app", "../../modules/app"),
			"stacks/b/main.tf":         marked,
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(majors))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.4.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(
			t,
			strings.Replace(marked, `"1.2.0"`, `"1.4.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/b/main.tf"),
		)
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | modules/app/variables.tf (`var.chart_version`) | "+
				"`1.2.0` | `2.1.0` | held on its major by `autoupdate:hold-major` |",
		)
		assert.Contains(t, result.PRDescription, "| `example-chart` | stacks/b/main.tf (`module.app`) | "+
			"`1.2.0` | `2.1.0` | held on its major by `autoupdate:hold-major` |")
	})

	t.Run("should let the hold comment win over the major hold on the same chain", func(t *testing.T) {
		t.Parallel()

		// given
		marked := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0" # autoupdate:hold-major`)
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.2.0" # autoupdate:hold`),
			"modules/tools/main.tf":    literalRelease("other-chart", "1.0.0"),
			"stacks/a/main.tf":         moduleCallTo("app", "../../modules/app"),
			"stacks/b/main.tf":         marked,
		})
		charts := map[string][]entities.ChartVersion{
			"example-chart": majors["example-chart"],
			"other-chart":   versions("1.0.0", "1.1.0"),
		}
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(charts))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.2.0" # autoupdate:hold`),
			readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, marked, readRepositoryFile(t, repoDir, "stacks/b/main.tf"))
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | stacks/b/main.tf (`module.app`) | `1.2.0` | `2.1.0` | an `autoupdate:hold` comment holds it |",
		)
		assert.NotContains(t, result.PRDescription, "held on its major")
	})

	t.Run("should read a hold marker with any other suffix as the hold comment", func(t *testing.T) {
		t.Parallel()

		// given
		misspelt := strings.Replace(heldOnMajor, "autoupdate:hold-major", "autoupdate:hold-majority", 1)
		moving := literalRelease("other-chart", "1.0.0")
		repoDir := writeRepository(t, map[string]string{"main.tf": misspelt + "\n" + moving})
		charts := map[string][]entities.ChartVersion{
			"example-chart": majors["example-chart"],
			"other-chart":   versions("1.0.0", "1.1.0"),
		}
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(charts))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), misspelt)
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | main.tf | `1.2.0` | `2.1.0` | an `autoupdate:hold` comment holds it |")
	})
}

func TestApplyUpdatesLeavesUnsupportedChartPinsAlone(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "should leave alone a release whose repository is computed",
			files: map[string]string{"main.tf": helmRelease("app",
				`"${var.registry}/charts"`, `"example-chart"`, `"1.2.0"`)},
		},
		{
			name: "should leave alone a release whose repository is served over plain HTTP",
			files: map[string]string{"main.tf": helmRelease("app",
				`"http://charts.example.com"`, `"example-chart"`, `"1.2.0"`)},
		},
		{
			name: "should leave alone a chart kept beside the code",
			files: map[string]string{"main.tf": helmRelease("app",
				`"https://charts.example.com"`, `"${path.module}/chart"`, `"1.2.0"`)},
		},
		{
			name: "should leave alone a chart named by a path",
			files: map[string]string{"main.tf": helmRelease("app",
				`"https://charts.example.com"`, `"./charts/app"`, `"1.2.0"`)},
		},
		{
			name: "should leave alone a version set from outside the repository",
			files: map[string]string{
				"main.tf": helmRelease(
					"app",
					`"https://charts.example.com"`,
					`"example-chart"`,
					`var.chart_version`,
				),
				"variables.tf": "variable \"chart_version\" {\n  type = string\n}\n",
			},
		},
		{
			name: "should leave alone a variable declared in another module",
			files: map[string]string{
				"main.tf": helmRelease(
					"app",
					`"https://charts.example.com"`,
					`"example-chart"`,
					`var.chart_version`,
				),
				"modules/x/variables.tf": "variable \"chart_version\" {\n  default = \"1.2.0\"\n}\n",
			},
		},
		{
			name: "should leave alone a version that is a range",
			files: map[string]string{"main.tf": helmRelease("app",
				`"https://charts.example.com"`, `"example-chart"`, `"~> 1.2"`)},
		},
		{
			name: "should leave alone a variable releases of two charts read",
			files: map[string]string{
				"main.tf": helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `var.chart_version`) +
					"\n" + helmRelease("other", `"https://charts.example.com"`, `"other-chart"`, `var.chart_version`),
				"variables.tf": "variable \"chart_version\" {\n  default = \"1.2.0\"\n}\n",
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := writeRepository(t, testCase.files)
			index := publishing(map[string][]entities.ChartVersion{
				"example-chart": versions("1.2.0", "1.3.0"),
				"other-chart":   versions("1.2.0", "1.3.0"),
			})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

			// then
			require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
			assert.Empty(t, index.Lookups)
			for name, content := range testCase.files {
				assert.Equal(t, content, readRepositoryFile(t, repoDir, name))
			}
		})
	}
}

func TestApplyUpdatesReadsChartRepositories(t *testing.T) {
	t.Parallel()

	t.Run(
		"should take the version of highest precedence, not the first listed nor the latest created",
		func(t *testing.T) {
			t.Parallel()

			// given: a fix to the older line, listed first and published last
			var requests atomic.Int32
			server := httptest.NewTLSServer(chartIndexHandler(`apiVersion: v1
entries:
  example-chart:
    - version: 1.9.5
      appVersion: "1.9.5"
      created: "2026-11-30T00:00:00Z"
    - version: 2.1.0
      appVersion: "2.1.0"
      created: "2026-10-01T00:00:00Z"
    - version: 2.0.3
      appVersion: "2.0.3"
      created: "2026-11-15T00:00:00Z"
    - version: 1.9.0
      appVersion: "1.9.0"
      created: "2026-06-01T00:00:00Z"
`, &requests))
			t.Cleanup(server.Close)
			repoDir := writeRepository(t, map[string]string{
				"main.tf": helmRelease("app", `"`+server.URL+`"`, `"example-chart"`, `"1.9.0"`),
			})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(
				helmchart.NewIndexRepositoryWithDeps(server.Client(), &repositorydoubles.StubImageRegistryRepository{}))

			// when
			result, err := updater.ApplyUpdates(
				t.Context(),
				repoDir,
				noModuleSources(),
				consumerRepo(),
				withMajors(true),
			)

			// then
			require.NoError(t, err)
			assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), `version    = "2.1.0"`)
			assert.Contains(
				t,
				result.PRDescription,
				"| `example-chart` | main.tf | `1.9.0` → `2.1.0` | `1.9.0` → `2.1.0` |",
			)
		},
	)

	t.Run("should leave the pin alone and say so when its repository cannot be reached", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		server := httptest.NewTLSServer(chartIndexHandler(
			"apiVersion: v1\nentries:\n  example-chart:\n    - version: 1.3.0\n", &requests))
		t.Cleanup(server.Close)
		unreachable := httptest.NewTLSServer(http.NotFoundHandler())
		unreachable.Close()
		unreachableRelease := helmRelease("unreachable", `"`+unreachable.URL+`"`, `"other-chart"`, `"1.0.0"`)
		repoDir := writeRepository(t, map[string]string{
			"main.tf": helmRelease("app", `"`+server.URL+`"`, `"example-chart"`, `"1.2.0"`) + "\n" + unreachableRelease,
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(
			helmchart.NewIndexRepositoryWithDeps(server.Client(), &repositorydoubles.StubImageRegistryRepository{}))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), unreachableRelease)
		assert.Contains(t, result.PRDescription,
			"| `other-chart` | main.tf | `1.0.0` | — | `"+unreachable.URL+"` could not be read |")
	})

	t.Run("should read a repository once however many pins and repositories ask for it", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		server := httptest.NewTLSServer(chartIndexHandler(`apiVersion: v1
entries:
  example-chart:
    - version: 1.3.0
  other-chart:
    - version: 2.1.0
`, &requests))
		t.Cleanup(server.Close)
		releases := helmRelease("app", `"`+server.URL+`"`, `"example-chart"`, `"1.2.0"`) + "\n" +
			helmRelease("other", `"`+server.URL+`/"`, `"other-chart"`, `"2.0.0"`)
		firstRepo := writeRepository(t, map[string]string{"main.tf": releases})
		secondRepo := writeRepository(t, map[string]string{"stacks/app/main.tf": releases})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(
			helmchart.NewIndexRepositoryWithDeps(server.Client(), &repositorydoubles.StubImageRegistryRepository{}))

		// when
		_, firstErr := updater.ApplyUpdates(t.Context(), firstRepo, noModuleSources(), consumerRepo(), withMajors(true))
		_, secondErr := updater.ApplyUpdates(
			t.Context(),
			secondRepo,
			noModuleSources(),
			consumerRepo(),
			withMajors(true),
		)

		// then
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assert.Contains(t, readRepositoryFile(t, secondRepo, "stacks/app/main.tf"), `version    = "2.1.0"`)
		assert.Equal(t, int32(1), requests.Load())
	})

	t.Run("should move an oci:// chart along its registry's tags", func(t *testing.T) {
		t.Parallel()

		// given
		registry := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"registry.example.com/charts/example-chart": {"1.2.0", "1.3.0", "1.10.0"},
		}}
		repoDir := writeRepository(t, map[string]string{
			"main.tf": helmRelease("app", `"oci://registry.example.com/charts"`, `"example-chart"`, `"1.2.0"`),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(
			helmchart.NewIndexRepositoryWithDeps(http.DefaultClient, registry))

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "main.tf"), `version    = "1.10.0"`)
		assert.Contains(t, result.PRDescription, "| `example-chart` | main.tf | `1.2.0` → `1.10.0` | — |")
	})
}

// chartIndexHandler serves document as the index.yaml of a repository at the server's root,
// counting the requests for it.
func chartIndexHandler(document string, requests *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.yaml" {
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		_, _ = w.Write([]byte(document))
	})
}

func TestChooseChartVersion(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		current    string
		versions   []string
		allowMajor bool
		chosen     string
		newest     string
	}{
		{
			name:     "should compare numbers, not strings",
			current:  "1.2.0",
			versions: []string{"1.9.0", "1.10.0", "1.2.0"},
			chosen:   "1.10.0",
			newest:   "1.10.0",
		},
		{
			name:     "should never go back",
			current:  "1.5.0",
			versions: []string{"1.4.9", "1.0.0"},
		},
		{
			name:     "should keep the spelling of the version it moves to",
			current:  "v1.15.0",
			versions: []string{"v1.16.2", "v1.15.0", "v1.17.0-alpha.1"},
			chosen:   "v1.16.2",
			newest:   "v1.16.2",
		},
		{
			name:     "should never take a version that is not exact SemVer",
			current:  "1.2.0",
			versions: []string{"1.3", "latest", "1.2.1.5", "1.2.1"},
			chosen:   "1.2.1",
			newest:   "1.2.1",
		},
		{
			name:     "should take the release a pre-release pin leads to",
			current:  "2.0.0-rc.1",
			versions: []string{"2.0.0-rc.2", "2.0.0"},
			chosen:   "2.0.0",
			newest:   "2.0.0",
		},
		{
			name:     "should stay on the major and report the newer one when majors are refused",
			current:  "1.2.0",
			versions: []string{"3.0.0", "1.3.0", "2.5.0"},
			chosen:   "1.3.0",
			newest:   "3.0.0",
		},
		{
			name:       "should cross a major when majors are allowed",
			current:    "1.2.0",
			versions:   []string{"3.0.0", "1.3.0", "2.5.0"},
			allowMajor: true,
			chosen:     "3.0.0",
			newest:     "3.0.0",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// when
			chosen, newest := terraform.ChooseChartVersion(testCase.current, versions(testCase.versions...),
				testCase.allowMajor)

			// then
			assert.Equal(t, testCase.chosen, chosen)
			assert.Equal(t, testCase.newest, newest)
		})
	}
}

func TestGeneratePRDescriptionWithCharts(t *testing.T) {
	t.Parallel()

	t.Run("should list the chart upgrades in full when the others are only counted", func(t *testing.T) {
		t.Parallel()

		// given
		tasks := make([]terraform.UpgradeTask, 0, 7)
		for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
			tasks = append(tasks, terraform.NewUpgradeTask(entities.Dependency{
				Source: "git::https://github.com/example/" + name, CurrentVer: "1.0.0", FilePath: "main.tf",
			}, "1.1.0", "", terraform.DepKindModule))
		}
		tasks = append(tasks, terraform.NewChartUpgradeTask(entities.Dependency{
			Name: "example-chart", Source: chartRepository, CurrentVer: "1.2.0", FilePath: "apps.tf",
		}, "1.3.0", "", "2.1.0"))

		// when
		description := terraform.GeneratePRDescription(tasks)

		// then
		assert.Contains(t, description, "This PR upgrades **6** Terraform dependencies:")
		assert.Contains(t, description, "- **6** module upgrades\n")
		assert.Contains(t, description, "### Helm charts")
		assert.Contains(t, description, "| `example-chart` | apps.tf | `1.2.0` → `1.3.0` | — → `2.1.0` |")
		assert.Contains(
			t,
			description,
			"—: the chart repository does not list the application version of that release.",
		)
	})
}

func TestDependencyChangesForCharts(t *testing.T) {
	t.Parallel()

	t.Run("should state a chart upgrade under the Helm chart subject, by the chart's name", func(t *testing.T) {
		t.Parallel()

		// given
		upgrades := []terraform.UpgradeTask{terraform.NewChartUpgradeTask(entities.Dependency{
			Name: "example-chart", Source: chartRepository, CurrentVer: "1.2.0",
		}, "1.3.0", "2.0.0", "2.1.0")}

		// when
		changes := terraform.DependencyChanges(upgrades)

		// then
		assert.Equal(t, []entities.DependencyChange{
			{Subject: entities.SubjectHelmChart, Name: "example-chart", From: "1.2.0", To: "1.3.0"},
		}, changes)
	})
}

func TestApplyUpdatesScopesChartPins(t *testing.T) {
	t.Parallel()

	environments := entities.SeparatePullRequest{
		Name: "environments", Paths: []string{"environments/**"}, Repositories: nil,
	}
	releases := entities.SeparatePullRequest{
		Name: "releases", Paths: []string{"modules/app/main.tf"}, Repositories: nil,
	}
	environmentRelease := helmRelease("env", `"https://charts.example.com"`, `"example-chart"`, `"1.2.0"`)
	moduleRelease := helmRelease("app", `"https://charts.example.com"`, `"other-chart"`, `var.chart_version`)
	moduleVariables := "variable \"chart_version\" {\n  default = \"2.0.0\"\n}\n"

	testCases := []struct {
		name           string
		scope          entities.PathScope
		environmentPin string
		moduleDefault  string
		lookups        []string
		err            error
	}{
		{
			name:           "should move only the pins of the files a separate pull request carries",
			scope:          entities.NewPathScope([]entities.SeparatePullRequest{environments}, "environments"),
			environmentPin: `"1.3.0"`,
			moduleDefault:  `"2.0.0"`,
			lookups:        []string{chartRepository + " example-chart"},
			err:            nil,
		},
		{
			name:           "should leave a separate pull request's pins to it",
			scope:          entities.NewPathScope([]entities.SeparatePullRequest{environments}, ""),
			environmentPin: `"1.2.0"`,
			moduleDefault:  `"2.1.0"`,
			lookups:        []string{chartRepository + " other-chart"},
			err:            nil,
		},
		{
			name:           "should leave a variable's default to the pull request carrying its file",
			scope:          entities.NewPathScope([]entities.SeparatePullRequest{environments, releases}, "releases"),
			environmentPin: `"1.2.0"`,
			moduleDefault:  `"2.0.0"`,
			lookups:        nil,
			err:            repositories.ErrNoUpdatesNeeded,
		},
		{
			name:           "should move a variable's default whose release another pull request carries",
			scope:          entities.NewPathScope([]entities.SeparatePullRequest{environments, releases}, ""),
			environmentPin: `"1.2.0"`,
			moduleDefault:  `"2.1.0"`,
			lookups:        []string{chartRepository + " other-chart"},
			err:            nil,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := writeRepository(t, map[string]string{
				"environments/prod/main.tf": environmentRelease,
				"modules/app/main.tf":       moduleRelease,
				"modules/app/variables.tf":  moduleVariables,
			})
			index := publishing(map[string][]entities.ChartVersion{
				"example-chart": versions("1.2.0", "1.3.0"),
				"other-chart":   versions("2.0.0", "2.1.0"),
			})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			//nolint:exhaustruct // only the major setting and the scope matter to these runs
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(),
				entities.UpdateOptions{AllowMajorUpdates: true, PathScope: testCase.scope})

			// then
			if testCase.err != nil {
				require.ErrorIs(t, err, testCase.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, strings.Replace(environmentRelease, `"1.2.0"`, testCase.environmentPin, 1),
				readRepositoryFile(t, repoDir, "environments/prod/main.tf"))
			assert.Equal(t, moduleRelease, readRepositoryFile(t, repoDir, "modules/app/main.tf"))
			assert.Equal(t, strings.Replace(moduleVariables, `"2.0.0"`, testCase.moduleDefault, 1),
				readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
			assert.Equal(t, testCase.lookups, index.Lookups)
		})
	}
}
