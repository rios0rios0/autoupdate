package terraform_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// rootVariable declares a root module's chart_version, with no default.
const rootVariable = "variable \"chart_version\" {\n  type = string\n}\n"

// terragruntConfig renders a Terragrunt configuration whose terraform block names source,
// followed by body.
func terragruntConfig(source, body string) string {
	return "terraform {\n  source = \"" + source + "\"\n}\n\n" + body
}

func TestApplyUpdatesFollowsChainsToTheRootModules(t *testing.T) {
	t.Parallel()

	t.Run("should move every default along a chain of module calls, the overridden ones included", func(t *testing.T) {
		t.Parallel()

		// given: the release reads a variable with no default, which a shared module passes
		// from its own variable, which two root modules set from theirs
		shared := moduleCallTo("app", "../app", `chart_version = var.app_chart_version`)
		sharedVariables := "variable \"app_chart_version\" {\n  default = \"1.2.0\"\n}\n"
		stack := moduleCallTo("common", "../../modules/common", `app_chart_version = var.app_chart_version`)
		stackVariables := "variable \"app_chart_version\" {\n  default = \"1.2.0\" # the version deployed\n}\n"
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":         chartModuleRelease(),
			"modules/app/variables.tf":    rootVariable,
			"modules/common/main.tf":      shared,
			"modules/common/variables.tf": sharedVariables,
			"stacks/east/main.tf":         stack,
			"stacks/east/variables.tf":    stackVariables,
			"stacks/west/main.tf":         stack,
			"stacks/west/variables.tf":    stackVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		for _, name := range []string{"modules/common/variables.tf", "stacks/east/variables.tf", "stacks/west/variables.tf"} {
			original := map[bool]string{true: sharedVariables, false: stackVariables}[name == "modules/common/variables.tf"]
			assert.Equal(
				t,
				strings.Replace(original, `"1.2.0"`, `"1.3.0"`, 1),
				readRepositoryFile(t, repoDir, name),
				name,
			)
		}
		assert.Equal(t, stack, readRepositoryFile(t, repoDir, "stacks/east/main.tf"))
		assert.Equal(t, "chore(deps): updated `example-chart` to `1.3.0`", result.PRTitle)
		assert.Equal(t, "chore/upgrade-example-chart-1.3.0", result.BranchName)
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | stacks/west/variables.tf (`var.app_chart_version`) | `1.2.0` → `1.3.0` | — |")
	})

	t.Run("should hold the whole chain from a hold comment on a root module's default", func(t *testing.T) {
		t.Parallel()

		// given
		shared := moduleCallTo("app", "../app", `chart_version = var.app_chart_version`)
		sharedVariables := "variable \"app_chart_version\" {\n  default = \"1.2.0\"\n}\n"
		stack := moduleCallTo("common", "../../modules/common", `app_chart_version = var.app_chart_version`)
		stackVariables := "variable \"app_chart_version\" {\n  default = \"1.2.0\" # autoupdate:hold\n}\n"
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":         chartModuleRelease(),
			"modules/app/variables.tf":    rootVariable,
			"modules/common/main.tf":      shared,
			"modules/common/variables.tf": sharedVariables,
			"stacks/east/main.tf":         stack,
			"stacks/east/variables.tf":    stackVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Equal(t, sharedVariables, readRepositoryFile(t, repoDir, "modules/common/variables.tf"))
		assert.Equal(t, stackVariables, readRepositoryFile(t, repoDir, "stacks/east/variables.tf"))
	})

	t.Run("should end a cycle of module calls without looping", func(t *testing.T) {
		t.Parallel()

		// given: two modules call each other, passing the variable back and forth
		first := chartModuleRelease() + moduleCallTo("other", "../other", `chart_version = var.chart_version`)
		second := moduleCallTo("app", "../app", `chart_version = var.chart_version`)
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":        first,
			"modules/app/variables.tf":   chartModuleVariables(`"1.2.0"`),
			"modules/other/main.tf":      second,
			"modules/other/variables.tf": chartModuleVariables(`"1.2.0"`),
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/other/variables.tf"))
	})
}

func TestApplyUpdatesFollowsTerragruntInputs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		// files are the Terragrunt configurations; the root module is stacks/web.
		files map[string]string
		// moved are the files where every "1.2.0" moves to "1.3.0", unless only is set.
		moved []string
		// only, when set, is the one text of the moved files that moves, to its "1.3.0" form.
		only string
	}{
		{
			name: "should move a literal input of the configuration naming the root module",
			files: map[string]string{
				"environments/web/terragrunt.hcl": terragruntConfig("${get_path_to_repo_root()}//stacks/web",
					"inputs = {\n  chart_version = \"1.2.0\"\n}\n"),
			},
			moved: []string{"environments/web/terragrunt.hcl"},
		},
		{
			name: "should read a source relative to the configuration, with its double slash",
			files: map[string]string{
				"environments/web/terragrunt.hcl": terragruntConfig("../../stacks//web",
					"inputs = {\n  chart_version = \"1.2.0\"\n}\n"),
			},
			moved: []string{"environments/web/terragrunt.hcl"},
		},
		{
			name: "should move a local the input reads, and a merged object's input",
			files: map[string]string{
				"environments/web/terragrunt.hcl": terragruntConfig("${get_repo_root()}/stacks/web",
					"locals {\n  version = \"1.2.0\"\n}\n\n"+
						"inputs = merge(local.shared, {\n  chart_version = local.version\n})\n"),
			},
			moved: []string{"environments/web/terragrunt.hcl"},
		},
		{
			name: "should move the inputs of an included root configuration and of the configuration including it",
			files: map[string]string{
				"environments/root.hcl": terragruntConfig(
					"${get_path_to_repo_root()}//stacks/${basename(get_terragrunt_dir())}",
					"inputs = merge({\n  chart_version = \"1.2.0\"\n}, dependency.base.outputs)\n"),
				"environments/web/terragrunt.hcl": "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\n\n" +
					"inputs = {\n  chart_version = \"1.2.0\"\n}\n",
			},
			moved: []string{"environments/root.hcl", "environments/web/terragrunt.hcl"},
		},
		{
			name: "should follow an include written as a path, and a quoted input name",
			files: map[string]string{
				"environments/root.hcl": terragruntConfig("${get_terragrunt_dir()}/../../stacks//web",
					"inputs = {\n  \"chart_version\" = \"1.2.0\"\n}\n"),
				"environments/web/terragrunt.hcl": "include {\n  path = \"${get_terragrunt_dir()}/../root.hcl\"\n}\n",
				"environments/api/terragrunt.hcl": "include {\n  path = \"../root.hcl\"\n}\n",
			},
			moved: []string{"environments/root.hcl"},
		},
		{
			name: "should move every entry of a local map indexed by a computed key",
			files: map[string]string{
				"environments/web/terragrunt.hcl": terragruntConfig("${get_path_to_repo_root()}//stacks/web",
					"locals {\n  versions = {\n    dev  = \"1.2.0\"\n    prod = \"1.2.0\"\n  }\n}\n\n"+
						"inputs = {\n  chart_version = local.versions[get_env(\"TIER\")]\n}\n"),
			},
			moved: []string{"environments/web/terragrunt.hcl"},
		},
		{
			name: "should move the input of every object of a local map merged by a computed key",
			files: map[string]string{
				"environments/web/terragrunt.hcl": terragruntConfig("${get_path_to_repo_root()}//stacks/web",
					"locals {\n  pins = {\n    dev  = { chart_version = \"1.2.0\" }\n"+
						"    prod = { chart_version = \"1.2.0\" }\n  }\n}\n\n"+
						"inputs = merge({ name = \"web\" }, local.pins[get_env(\"TIER\")])\n"),
			},
			moved: []string{"environments/web/terragrunt.hcl"},
		},
		{
			name: "should move a keyed entry of a local map, and leave the others",
			files: map[string]string{
				"environments/web/terragrunt.hcl": terragruntConfig("${get_path_to_repo_root()}//stacks/web",
					"locals {\n  versions = {\n    web = \"1.2.0\"\n  }\n  other = \"1.2.0\"\n}\n\n"+
						"inputs = {\n  chart_version = local.versions[\"web\"]\n}\n"),
			},
			moved: []string{"environments/web/terragrunt.hcl"},
			only:  `web = "1.2.0"`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			files := map[string]string{
				"stacks/web/main.tf":      chartModuleRelease(),
				"stacks/web/variables.tf": rootVariable,
			}
			maps.Copy(files, testCase.files)
			repoDir := writeRepository(t, files)
			index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

			// then
			require.NoError(t, err)
			for name, content := range testCase.files {
				expected := content
				switch {
				case !slices.Contains(testCase.moved, name):
				case testCase.only != "":
					expected = strings.Replace(
						content,
						testCase.only,
						strings.Replace(testCase.only, "1.2.0", "1.3.0", 1),
						1,
					)
				default:
					expected = strings.ReplaceAll(content, `"1.2.0"`, `"1.3.0"`)
				}
				assert.Equal(t, expected, readRepositoryFile(t, repoDir, name), name)
			}
		})
	}
}

func TestApplyUpdatesFollowsTerragruntInputsToSeveralRootModules(t *testing.T) {
	t.Parallel()

	t.Run("should match a source segment Terragrunt computes against every root module there", func(t *testing.T) {
		t.Parallel()

		// given
		config := terragruntConfig("${get_path_to_repo_root()}//stacks/web/${local.cloud}",
			"inputs = {\n  chart_version = \"1.2.0\"\n}\n")
		other := "variable \"chart_version\" {\n  default = \"1.2.0\"\n}\n"
		repoDir := writeRepository(t, map[string]string{
			"environments/web/root.hcl":    config,
			"stacks/web/east/main.tf":      chartModuleRelease(),
			"stacks/web/east/variables.tf": rootVariable,
			"stacks/web/west/main.tf":      chartModuleRelease(),
			"stacks/web/west/variables.tf": other,
			"stacks/web/east/nested/main.tf": helmRelease(
				"nested",
				`"https://charts.example.com"`,
				`"nested-chart"`,
				`var.chart_version`,
			),
			"stacks/web/east/nested/vars.tf": rootVariable,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(config, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/web/root.hcl"))
		assert.Equal(t, strings.Replace(other, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/web/west/variables.tf"))
		assert.Contains(t, result.PRDescription,
			"| `example-chart` | environments/web/root.hcl (`inputs.chart_version`) | `1.2.0` → `1.3.0` | — |")
		assert.NotContains(t, result.PRDescription, "nested-chart")
	})
}

func TestApplyUpdatesGuardsComputedTerragruntSources(t *testing.T) {
	t.Parallel()

	t.Run("should move no input when a computed source names stacks feeding different charts", func(t *testing.T) {
		t.Parallel()

		// given: one configuration's source names every stack under stacks/, and the two
		// stacks feed the same variable name into different charts
		config := terragruntConfig("${get_path_to_repo_root()}//stacks/${local.name}",
			"inputs = {\n  chart_version = \"1.2.0\"\n}\n")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/terragrunt.hcl": config,
			"modules/tools/main.tf":           literalRelease("third-chart", "3.0.0"),
			"stacks/api/main.tf": helmRelease("api", `"https://charts.example.com"`, `"other-chart"`,
				`var.chart_version`),
			"stacks/api/variables.tf": rootVariable,
			"stacks/web/main.tf":      chartModuleRelease(),
			"stacks/web/variables.tf": rootVariable,
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.2.0", "1.3.0"),
			"other-chart":   versions("1.2.0", "1.4.0"),
			"third-chart":   versions("3.0.0", "3.1.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, config, readRepositoryFile(t, repoDir, "environments/web/terragrunt.hcl"))
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | stacks/web/main.tf (`var.chart_version`) | — | — | "+
				"the Terragrunt source at `environments/web/terragrunt.hcl:2` is computed and also names `stacks/api`, "+
				"whose `var.chart_version` is not known to feed the same chart |",
		)
		assert.Contains(
			t,
			result.PRDescription,
			"| `other-chart` | stacks/api/main.tf (`var.chart_version`) | — | — | "+
				"the Terragrunt source at `environments/web/terragrunt.hcl:2` is computed and also names `stacks/web`, "+
				"whose `var.chart_version` is not known to feed the same chart |",
		)
	})

	t.Run("should count an ambiguous configuration as leaving a root module's default to deploy", func(t *testing.T) {
		t.Parallel()

		// given: the web stack's default is not a literal, so whether it deploys decides
		// whether it is reported
		config := terragruntConfig("${get_path_to_repo_root()}//stacks/${local.name}",
			"inputs = {\n  chart_version = \"1.2.0\"\n}\n")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/terragrunt.hcl": config,
			"modules/tools/main.tf":           literalRelease("third-chart", "3.0.0"),
			"stacks/api/main.tf": helmRelease("api", `"https://charts.example.com"`, `"other-chart"`,
				`var.chart_version`),
			"stacks/api/variables.tf": rootVariable,
			"stacks/web/main.tf":      chartModuleRelease(),
			"stacks/web/variables.tf": chartModuleVariables(`"${local.version}"`),
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.2.0", "1.3.0"),
			"other-chart":   versions("1.2.0", "1.4.0"),
			"third-chart":   versions("3.0.0", "3.1.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, config, readRepositoryFile(t, repoDir, "environments/web/terragrunt.hcl"))
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | stacks/web/main.tf (`var.chart_version`) | — | — | "+
				"`var.chart_version` of `stacks/web` is left to its default somewhere, whose default is not a literal |",
		)
	})
}

func TestApplyUpdatesLeavesTerragruntInputsItCannotRead(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		config string
	}{
		{
			name: "should leave an input read from a dependency it does not declare",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/web",
				"inputs = {\n  chart_version = dependency.base.outputs.version\n}\n"),
		},
		{
			name: "should leave an input set by a function",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/web",
				"inputs = {\n  chart_version = lower(\"1.2.0\")\n}\n"),
		},
		{
			name: "should leave an input set by a conditional",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/web",
				"inputs = {\n  chart_version = true ? \"1.2.0\" : \"1.1.0\"\n}\n"),
		},
		{
			name: "should leave inputs read from another configuration",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/web",
				"inputs = read_terragrunt_config(\"pins.hcl\").inputs\n"),
		},
		{
			name: "should leave an input held by a hold comment",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/web",
				"inputs = {\n  chart_version = \"1.2.0\" # autoupdate:hold\n}\n"),
		},
		{
			name: "should leave the input of a configuration naming another root module",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/api",
				"inputs = {\n  chart_version = \"1.2.0\"\n}\n"),
		},
		{
			name: "should leave the input of a configuration whose source is computed by a call",
			config: terragruntConfig("${get_path_to_repo_root()}//stacks/${lower(\"WEB\")}",
				"inputs = {\n  chart_version = \"1.2.0\"\n}\n"),
		},
		{
			name: "should leave the input of a remote source",
			config: terragruntConfig("git::https://example.com/org/stacks.git//web?ref=1.0.0",
				"inputs = {\n  chart_version = \"1.2.0\"\n}\n"),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := writeRepository(t, map[string]string{
				"environments/web/terragrunt.hcl": testCase.config,
				"stacks/web/main.tf":              chartModuleRelease(),
				"stacks/web/variables.tf":         rootVariable,
			})
			index := publishing(
				map[string][]entities.ChartVersion{"example-chart": versions("1.1.0", "1.2.0", "1.3.0")},
			)
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

			// then
			if err != nil {
				require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
			}
			assert.Equal(t, testCase.config, readRepositoryFile(t, repoDir, "environments/web/terragrunt.hcl"))
		})
	}

	t.Run("should never read a Terraform test file as a configuration", func(t *testing.T) {
		t.Parallel()

		// given
		test := terragruntConfig(
			"${get_path_to_repo_root()}//stacks/web",
			"inputs = {\n  chart_version = \"1.2.0\"\n}\n",
		)
		repoDir := writeRepository(t, map[string]string{
			"stacks/web/main.tf":                 chartModuleRelease(),
			"stacks/web/variables.tf":            rootVariable,
			"stacks/web/tests/smoke.tftest.hcl":  test,
			"environments/web/main.tfmock.hcl":   test,
			"examples/web/terragrunt.hcl":        test,
			"environments/.terraform.lock.hcl":   test,
			"environments/.terragrunt-cache/x.h": test,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Equal(t, test, readRepositoryFile(t, repoDir, "stacks/web/tests/smoke.tftest.hcl"))
		assert.Equal(t, test, readRepositoryFile(t, repoDir, "environments/.terraform.lock.hcl"))
	})
}

func TestApplyUpdatesReportsTerragruntInputsItCannotRead(t *testing.T) {
	t.Parallel()

	t.Run("should list an input read from a dependency under Not applied, and move the rest", func(t *testing.T) {
		t.Parallel()

		// given: one configuration reads the version from another stack's outputs, a second
		// writes it, and an unrelated release moves so that a pull request is opened
		reading := terragruntConfig("${get_path_to_repo_root()}//stacks/web",
			"inputs = {\n  chart_version = dependency.base.outputs.version\n}\n")
		writing := terragruntConfig("${get_path_to_repo_root()}//stacks/web",
			"inputs = {\n  chart_version = \"1.2.0\"\n}\n")
		repoDir := writeRepository(t, map[string]string{
			"environments/dev/terragrunt.hcl":  reading,
			"environments/prod/terragrunt.hcl": writing,
			"modules/tools/main.tf":            literalRelease("other-chart", "1.0.0"),
			"stacks/web/main.tf":               chartModuleRelease(),
			"stacks/web/variables.tf":          rootVariable,
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.2.0", "1.3.0"),
			"other-chart":   versions("1.0.0", "1.1.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, reading, readRepositoryFile(t, repoDir, "environments/dev/terragrunt.hcl"))
		assert.Equal(t, strings.Replace(writing, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/prod/terragrunt.hcl"))
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | stacks/web/main.tf (`var.chart_version`) | — | — | "+
				"the Terragrunt input at `environments/dev/terragrunt.hcl:6` reads a dependency output: "+
				"no dependency `base` is declared |",
		)
	})
}

func TestApplyUpdatesScopesTerragruntInputs(t *testing.T) {
	t.Parallel()

	t.Run("should move an input only in the pull request carrying its configuration", func(t *testing.T) {
		t.Parallel()

		// given
		environments := []entities.SeparatePullRequest{{
			Name: "environments", Paths: []string{"environments/**"}, Repositories: nil,
		}}
		config := terragruntConfig(
			"${get_path_to_repo_root()}//stacks/web",
			"inputs = {\n  chart_version = \"1.2.0\"\n}\n",
		)
		files := map[string]string{
			"environments/web/terragrunt.hcl": config,
			"stacks/web/main.tf":              chartModuleRelease(),
			"stacks/web/variables.tf":         rootVariable,
		}
		charts := map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")}

		// when
		moved := make(map[string]string)
		for _, name := range []string{"", "environments"} {
			repoDir := writeRepository(t, files)
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(charts))
			//nolint:exhaustruct // only the major setting and the scope matter to these runs
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(),
				entities.UpdateOptions{AllowMajorUpdates: true, PathScope: entities.NewPathScope(environments, name)})
			if err != nil {
				require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
			}
			moved[name] = readRepositoryFile(t, repoDir, "environments/web/terragrunt.hcl")
		}

		// then
		assert.Equal(t, config, moved[""])
		assert.Equal(t, strings.Replace(config, `"1.2.0"`, `"1.3.0"`, 1), moved["environments"])
	})
}

func TestScanAllDependenciesReadsTerragruntInputs(t *testing.T) {
	t.Parallel()

	t.Run("should find a chart pin a Terragrunt input sets when scanning through the provider", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"environments/web/terragrunt.hcl": terragruntConfig("${get_path_to_repo_root()}//stacks/web",
				"inputs = {\n  chart_version = \"1.2.0\"\n}\n"),
			"stacks/web/main.tf":      chartModuleRelease(),
			"stacks/web/variables.tf": rootVariable,
		}
		listed := make([]entities.File, 0, len(files))
		for name := range files {
			listed = append(listed, entities.File{Path: name, IsDir: false})
		}
		spy := repositorydoubles.NewSpyProviderRepositoryBuilder().WithFiles(listed).WithFileContents(files).BuildSpy()

		// when
		deps := terraform.ScanAllDependencies(
			t.Context(),
			terraform.NewUpdaterRepositoryForTest(nil),
			extensionListingProvider{
				SpyProviderRepository: spy,
			},
			entities.Repository{Organization: "org", Name: "repo"},
		)

		// then
		require.Len(t, deps, 1)
		assert.Equal(t, terraform.DepKindChart, deps[0].Kind)
		assert.Equal(t, "environments/web/terragrunt.hcl", deps[0].Dependency.FilePath)
		assert.Equal(t, "1.2.0", deps[0].Dependency.CurrentVer)
	})
}

func TestChangelogEntriesFoldAChain(t *testing.T) {
	t.Parallel()

	t.Run("should state a chart moved at several places once", func(t *testing.T) {
		t.Parallel()

		// given
		dep := entities.Dependency{Name: "example-chart", Source: chartRepository, CurrentVer: "1.2.0"}
		first, second := dep, dep
		first.FilePath, second.FilePath = "stacks/east/variables.tf", "stacks/west/variables.tf"
		upgrades := []terraform.UpgradeTask{
			terraform.NewUpgradeTask(first, "1.3.0", "", terraform.DepKindChart),
			terraform.NewUpgradeTask(second, "1.3.0", "", terraform.DepKindChart),
		}

		// when
		entries := terraform.ChangelogEntries(upgrades)

		// then
		assert.Equal(t, []string{"- changed the Helm chart `example-chart` from `1.2.0` to `1.3.0`"}, entries)
		assert.Equal(t, "chore(deps): updated `example-chart` to `1.3.0`", terraform.GeneratePRTitle(upgrades))
	})
}

func TestDistinctUpgradesFoldOnlyCharts(t *testing.T) {
	t.Parallel()

	t.Run("should still count a module moved in two files twice", func(t *testing.T) {
		t.Parallel()

		// given
		dep := entities.Dependency{
			Name:       "network",
			Source:     "git::https://example.com/org/network.git",
			CurrentVer: "v1.0.0",
		}
		first, second := dep, dep
		first.FilePath, second.FilePath = "stacks/east/main.tf", "stacks/west/main.tf"
		upgrades := []terraform.UpgradeTask{
			terraform.NewUpgradeTask(first, "v1.1.0", "", terraform.DepKindModule),
			terraform.NewUpgradeTask(second, "v1.1.0", "", terraform.DepKindModule),
		}

		// when
		title := terraform.GeneratePRTitle(upgrades)

		// then
		assert.Equal(t, "chore(deps): updated 2 Terraform dependencies", title)
		assert.Equal(t, "chore/upgrade-2-dependencies", terraform.GenerateBranchName(upgrades))
	})
}
