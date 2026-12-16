package terraform_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
)

// chartModuleRelease renders a module's release of example-chart at the version its caller
// passes as chart_version.
func chartModuleRelease() string {
	return helmRelease("app", `"https://charts.example.com"`, `"example-chart"`, `var.chart_version`)
}

// chartModuleVariables declares the module's chart_version with a default of version.
func chartModuleVariables(version string) string {
	return "variable \"chart_version\" {\n  type    = string\n  default = " + version + "\n}\n"
}

// moduleCallTo renders a module block calling source, with one argument per line from the
// block's third line on.
func moduleCallTo(name, source string, arguments ...string) string {
	var sb strings.Builder
	sb.WriteString(`module "` + name + `" {` + "\n")
	sb.WriteString(`  source = "` + source + `"` + "\n")
	for _, argument := range arguments {
		sb.WriteString("  " + argument + "\n")
	}
	sb.WriteString("}\n")
	return sb.String()
}

// literalRelease renders a release, named after its chart, pinning chart at version, written in
// the release.
func literalRelease(chart, version string) string {
	return helmRelease(chart, `"https://charts.example.com"`, `"`+chart+`"`, `"`+version+`"`)
}

func TestApplyUpdatesFollowsModuleCalls(t *testing.T) {
	t.Parallel()

	t.Run("should move the literal a module call passes, and the default it overrides with it", func(t *testing.T) {
		t.Parallel()

		// given
		caller := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`)
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.2.0"`),
			"stacks/app/main.tf":       caller,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(
			t,
			strings.Replace(caller, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/app/main.tf"),
		)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, "chore(deps): updated `example-chart` to `1.3.0`", result.PRTitle)
		assert.Equal(t, "chore(deps): upgraded `example-chart` from `1.2.0` to `1.3.0`", result.CommitMessage)
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | stacks/app/main.tf (`module.app`) | `1.2.0` → `1.3.0` | — |")
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | modules/app/variables.tf (`var.chart_version`) | `1.2.0` → `1.3.0` | — |")
		assert.Equal(t, []string{chartRepository + " example-chart", chartRepository + " example-chart"}, index.Lookups)
	})

	t.Run("should move the default of the caller's own variable a module call passes", func(t *testing.T) {
		t.Parallel()

		// given
		caller := moduleCallTo("app", "../../modules/app", `chart_version = var.app_chart_version`)
		callerVariables := "variable \"app_chart_version\" {\n  default = \"1.2.0\"\n}\n"
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.2.0"`),
			"stacks/app/main.tf":       caller,
			"stacks/app/variables.tf":  callerVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(callerVariables, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/app/variables.tf"))
		assert.Equal(t, caller, readRepositoryFile(t, repoDir, "stacks/app/main.tf"))
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | stacks/app/variables.tf (`var.app_chart_version`) | `1.2.0` → `1.3.0` | — |")
	})

	t.Run("should move the module's default too when another call leaves the variable to it", func(t *testing.T) {
		t.Parallel()

		// given
		overriding := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`)
		deferring := moduleCallTo("app", "../../modules/app")
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
			"stacks/a/main.tf":         overriding,
			"stacks/b/main.tf":         deferring,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, strings.Replace(overriding, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/a/main.tf"))
		assert.Equal(t, deferring, readRepositoryFile(t, repoDir, "stacks/b/main.tf"))
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | modules/app/variables.tf (`var.chart_version`) | `1.0.0` → `1.3.0` | — |")
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | stacks/a/main.tf (`module.app`) | `1.2.0` → `1.3.0` | — |")
	})

	t.Run("should move the module's default when no module call of the repository is to it", func(t *testing.T) {
		t.Parallel()

		// given: calls to a registry module, to another directory, and to a path that only
		// looks like the module's from where it is written
		calls := moduleCallTo("registry", "example/app/helm", `chart_version = "9.9.9"`) + "\n" +
			moduleCallTo("other", "../../modules/other", `chart_version = "9.9.9"`) + "\n" +
			moduleCallTo("lookalike", "../modules/app", `chart_version = "9.9.9"`)
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
			"stacks/app/main.tf":       calls,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, calls, readRepositoryFile(t, repoDir, "stacks/app/main.tf"))
	})

	t.Run("should hold every version of a chain from a hold comment on a module call", func(t *testing.T) {
		t.Parallel()

		// given
		holding := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0" # autoupdate:hold`)
		deferring := moduleCallTo("app", "../../modules/app")
		unrelated := literalRelease("other-chart", "1.0.0")
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
			"modules/tools/main.tf":    unrelated,
			"stacks/a/main.tf":         holding,
			"stacks/b/main.tf":         deferring,
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.0.0", "1.2.0", "1.3.0"),
			"other-chart":   versions("1.0.0", "1.1.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.0.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, holding, readRepositoryFile(t, repoDir, "stacks/a/main.tf"))
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | modules/app/variables.tf (`var.chart_version`) | "+
				"`1.0.0` | `1.3.0` | an `autoupdate:hold` comment holds it |",
		)
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | stacks/a/main.tf (`module.app`) | `1.2.0` | `1.3.0` | an `autoupdate:hold` comment holds it |",
		)
	})
}

func TestApplyUpdatesReportsModuleCallsItCannotFollow(t *testing.T) {
	// A call the scan cannot follow ends its own branch of the chain only: it is reported and
	// left as it is, and the rest of the chain moves.
	t.Parallel()

	testCases := []struct {
		name     string
		argument string
		files    map[string]string
		why      string
	}{
		{
			name:     "should report a call passing an interpolation",
			argument: `chart_version = "${var.major}.2.0"`,
			files:    nil,
			why:      "the module call at `stacks/app/main.tf:3` sets `chart_version` from an expression",
		},
		{
			name:     "should report a call passing a local",
			argument: `chart_version = local.chart_version`,
			files:    nil,
			why:      "the module call at `stacks/app/main.tf:3` sets `chart_version` from an expression",
		},
		{
			name:     "should report a call passing a variable without a default",
			argument: `chart_version = var.app_chart_version`,
			files: map[string]string{
				"stacks/app/variables.tf": "variable \"app_chart_version\" {\n  type = string\n}\n",
			},
			why: "the module call at `stacks/app/main.tf:3` sets `chart_version` from `var.app_chart_version`, " +
				"which has no default",
		},
		{
			name:     "should report a call passing a conditional",
			argument: `chart_version = var.pinned ? "1.2.0" : "1.3.0"`,
			files:    nil,
			why:      "the module call at `stacks/app/main.tf:3` sets `chart_version` from an expression",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given: a second call leaves the variable to the module and a third passes a
			// literal, both of which move whatever the first call sets
			files := map[string]string{
				"modules/app/main.tf":      chartModuleRelease(),
				"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
				"modules/tools/main.tf":    literalRelease("other-chart", "1.0.0"),
				"stacks/app/main.tf":       moduleCallTo("app", "../../modules/app", testCase.argument),
				"stacks/other/main.tf":     moduleCallTo("app", "../../modules/app"),
				"stacks/pinned/main.tf":    moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`),
			}
			maps.Copy(files, testCase.files)
			repoDir := writeRepository(t, files)
			index := publishing(map[string][]entities.ChartVersion{
				"example-chart": versions("1.0.0", "1.3.0"),
				"other-chart":   versions("1.0.0", "1.1.0"),
			})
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
			assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
			assert.Equal(t, files["stacks/app/main.tf"], readRepositoryFile(t, repoDir, "stacks/app/main.tf"))
			assert.Equal(t, strings.Replace(files["stacks/pinned/main.tf"], `"1.2.0"`, `"1.3.0"`, 1),
				readRepositoryFile(t, repoDir, "stacks/pinned/main.tf"))
			assert.Contains(t, result.PRDescription,
				"| `example-chart` | modules/app/main.tf (`var.chart_version`) | — | — | "+testCase.why+" |")
		})
	}
}

func TestApplyUpdatesScopesChartChains(t *testing.T) {
	t.Parallel()

	environments := []entities.SeparatePullRequest{{
		Name: "environments", Paths: []string{"environments/**"}, Repositories: nil,
	}}

	t.Run("should move a module's default a call in another pull request overrides in its own", func(t *testing.T) {
		t.Parallel()

		// given
		caller := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`)
		repoDir := writeRepository(t, map[string]string{
			"environments/prod/main.tf": caller,
			"modules/app/main.tf":       chartModuleRelease(),
			"modules/app/variables.tf":  chartModuleVariables(`"1.0.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		//nolint:exhaustruct // only the major setting and the scope matter to this run
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true, PathScope: entities.NewPathScope(environments, "")})

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, caller, readRepositoryFile(t, repoDir, "environments/prod/main.tf"))
	})

	t.Run("should move a call's literal in the pull request carrying the call", func(t *testing.T) {
		t.Parallel()

		// given
		caller := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`)
		repoDir := writeRepository(t, map[string]string{
			"environments/prod/main.tf": caller,
			"modules/app/main.tf":       chartModuleRelease(),
			"modules/app/variables.tf":  chartModuleVariables(`"1.0.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		//nolint:exhaustruct // only the major setting and the scope matter to this run
		_, err := updater.ApplyUpdates(
			t.Context(),
			repoDir,
			noModuleSources(),
			consumerRepo(),
			entities.UpdateOptions{
				AllowMajorUpdates: true,
				PathScope:         entities.NewPathScope(environments, "environments"),
			},
		)

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(caller, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/prod/main.tf"))
		assert.Equal(t, chartModuleVariables(`"1.0.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
	})

	t.Run("should report a chain it cannot follow in the pull request carrying the release only", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"environments/prod/main.tf":  moduleCallTo("app", "../../modules/app", `chart_version = local.version`),
			"environments/prod/tools.tf": literalRelease("other-chart", "1.0.0"),
			"modules/app/main.tf":        chartModuleRelease(),
			"modules/app/variables.tf":   chartModuleVariables(`"1.0.0"`),
			"modules/tools/main.tf":      literalRelease("third-chart", "3.0.0"),
		}
		charts := map[string][]entities.ChartVersion{
			"example-chart": versions("1.0.0", "1.3.0"),
			"other-chart":   versions("1.0.0", "1.1.0"),
			"third-chart":   versions("3.0.0", "3.1.0"),
		}
		reported := "the module call at `environments/prod/main.tf:3` sets `chart_version` from an expression"

		// when
		descriptions := make(map[string]string)
		for _, name := range []string{"", "environments"} {
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(charts))
			//nolint:exhaustruct // only the major setting and the scope matter to these runs
			result, err := updater.ApplyUpdates(t.Context(), writeRepository(t, files), noModuleSources(),
				consumerRepo(), entities.UpdateOptions{
					AllowMajorUpdates: true, PathScope: entities.NewPathScope(environments, name),
				})
			require.NoError(t, err)
			descriptions[name] = result.PRDescription
		}

		// then
		assert.Contains(t, descriptions[""], reported)
		assert.NotContains(t, descriptions["environments"], reported)
	})
}

func TestApplyUpdatesIgnoresExampleAndTestCalls(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		path   string
		source string
		// counts is whether the call is a caller deciding the chain, rather than an example.
		counts bool
	}{
		{
			name:   "should move the module's default when its only caller is an example passing a literal",
			path:   "examples/basic/main.tf",
			source: "../../modules/app",
			counts: false,
		},
		{
			name:   "should treat a caller under tests like an example, at any depth",
			path:   "modules/app/tests/basic/main.tf",
			source: "../..",
			counts: false,
		},
		{
			name:   "should treat a caller under example like an example",
			path:   "example/app/main.tf",
			source: "../../modules/app",
			counts: false,
		},
		{
			name:   "should treat a caller under test like an example",
			path:   "test/app/main.tf",
			source: "../../modules/app",
			counts: false,
		},
		{
			name:   "should treat a caller under testdata like an example",
			path:   "testdata/app/main.tf",
			source: "../../modules/app",
			counts: false,
		},
		{
			name:   "should treat a caller under fixtures like an example",
			path:   "fixtures/app/main.tf",
			source: "../../modules/app",
			counts: false,
		},
		{
			name:   "should count a caller whose directory is named like examples in another case",
			path:   "Examples/app/main.tf",
			source: "../../modules/app",
			counts: true,
		},
		{
			name:   "should count a caller whose directory only contains the name of one",
			path:   "stacks/latest/main.tf",
			source: "../../modules/app",
			counts: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			caller := moduleCallTo("app", testCase.source, `chart_version = "1.2.0"`)
			repoDir := writeRepository(t, map[string]string{
				"modules/app/main.tf":      chartModuleRelease(),
				"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
				testCase.path:              caller,
			})
			index := publishing(
				map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")},
			)
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

			// then
			require.NoError(t, err)
			moduleDefault := readRepositoryFile(t, repoDir, "modules/app/variables.tf")
			callerFile := readRepositoryFile(t, repoDir, testCase.path)
			assert.Equal(t, chartModuleVariables(`"1.3.0"`), moduleDefault)
			if testCase.counts {
				assert.Equal(t, strings.Replace(caller, `"1.2.0"`, `"1.3.0"`, 1), callerFile)
			} else {
				assert.Equal(t, caller, callerFile)
			}
		})
	}

	t.Run("should move the default and report nothing when an example passes an expression", func(t *testing.T) {
		t.Parallel()

		// given
		example := moduleCallTo("app", "../../modules/app", `chart_version = "${var.major}.2.0"`)
		repoDir := writeRepository(t, map[string]string{
			"examples/basic/main.tf":   example,
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, example, readRepositoryFile(t, repoDir, "examples/basic/main.tf"))
		assert.NotContains(t, result.PRDescription, "Not applied")
		assert.NotContains(t, result.PRDescription, "examples/basic")
	})

	t.Run("should follow only the real caller beside an example", func(t *testing.T) {
		t.Parallel()

		// given: the example leaves the variable to the module, which would have the module's
		// default deploy if the example were a caller
		deploying := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`)
		example := moduleCallTo("app", "../../modules/app")
		repoDir := writeRepository(t, map[string]string{
			"examples/basic/main.tf":   example,
			"modules/app/main.tf":      chartModuleRelease(),
			"modules/app/variables.tf": chartModuleVariables(`"1.0.0"`),
			"stacks/app/main.tf":       deploying,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.0.0", "1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(deploying, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/app/main.tf"))
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, example, readRepositoryFile(t, repoDir, "examples/basic/main.tf"))
		assert.NotContains(t, result.PRDescription, "examples/basic")
	})
}
