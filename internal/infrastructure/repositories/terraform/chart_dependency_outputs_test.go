package terraform_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
)

// familyOutput renders an output giving an object whose chart_version key is value.
func familyOutput(value string) string {
	return "output \"family\" {\n  value = {\n    other         = var.other\n    chart_version = " + value + "\n  }\n}\n"
}

// baseVariables declares the base stack's chart_version, with no default, and other.
const baseVariables = "variable \"chart_version\" {\n  type = string\n}\n\nvariable \"other\" {\n  type = string\n}\n"

// readingConfig is a configuration of the web stack whose chart_version is the base stack's
// family.chart_version output.
func readingConfig(configPath string) string {
	return terragruntConfig("${get_path_to_repo_root()}//stacks/web",
		"dependency \"base\" {\n  config_path = \""+configPath+"\"\n}\n\n"+
			"inputs = {\n  chart_version = dependency.base.outputs.family.chart_version\n}\n")
}

// writingConfig is a configuration of a base stack setting chart_version to 1.2.0.
func writingConfig(source string) string {
	return terragruntConfig(source, "inputs = {\n  chart_version = \"1.2.0\"\n  other         = \"x\"\n}\n")
}

func TestApplyUpdatesFollowsDependencyOutputs(t *testing.T) {
	t.Parallel()

	t.Run("should move the input of the configuration a dependency output comes from", func(t *testing.T) {
		t.Parallel()

		// given
		reading := readingConfig("${get_path_to_repo_root()}//environments/base")
		writing := writingConfig("${get_path_to_repo_root()}//stacks/base")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/terragrunt.hcl":  reading,
			"environments/base/terragrunt.hcl": writing,
			"stacks/web/main.tf":               chartModuleRelease(),
			"stacks/web/variables.tf":          rootVariable,
			"stacks/base/outputs.tf":           familyOutput("var.chart_version"),
			"stacks/base/variables.tf":         baseVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		result, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(writing, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/base/terragrunt.hcl"))
		assert.Equal(t, reading, readRepositoryFile(t, repoDir, "environments/web/terragrunt.hcl"))
		assert.Equal(t, "chore(deps): updated `example-chart` to `1.3.0`", result.PRTitle)
		assert.NotContains(t, result.PRDescription, "Not applied")
	})

	t.Run("should move the default behind a local the output gives", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{
			"environments/web/terragrunt.hcl":  readingConfig("${get_path_to_repo_root()}//environments/base"),
			"environments/base/terragrunt.hcl": terragruntConfig("${get_path_to_repo_root()}//stacks/base", ""),
			"stacks/web/main.tf":               chartModuleRelease(),
			"stacks/web/variables.tf":          rootVariable,
			"stacks/base/outputs.tf": familyOutput(
				"local.version",
			) + "\nlocals {\n  version = var.chart_version\n}\n",
			"stacks/base/variables.tf": chartModuleVariables(
				`"1.2.0"`,
			) + "\nvariable \"other\" {\n  type = string\n}\n",
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "stacks/base/variables.tf"), `default = "1.3.0"`)
	})

	t.Run("should follow a dependency an included file declares with path_relative_to_include", func(t *testing.T) {
		t.Parallel()

		// given: each web leaf includes a root naming the base leaf of the same name
		root := terragruntConfig(
			"${get_path_to_repo_root()}//stacks/web",
			"dependency \"base\" {\n  config_path = \"${get_path_to_repo_root()}//environments/base/${path_relative_to_include()}\"\n}\n\n"+
				"inputs = {\n  chart_version = dependency.base.outputs.family.chart_version\n}\n",
		)
		leaf := "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\n"
		writing := writingConfig("${get_path_to_repo_root()}//stacks/base")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/root.hcl":            root,
			"environments/web/dev/terragrunt.hcl":  leaf,
			"environments/base/dev/terragrunt.hcl": writing,
			"stacks/web/main.tf":                   chartModuleRelease(),
			"stacks/web/variables.tf":              rootVariable,
			"stacks/base/outputs.tf":               familyOutput("var.chart_version"),
			"stacks/base/variables.tf":             baseVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(writing, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/base/dev/terragrunt.hcl"))
	})

	t.Run("should read path_relative_to_include in a leaf against the file it includes", func(t *testing.T) {
		t.Parallel()

		// given: the leaf itself declares the dependency, and includes a root two levels up
		leaf := "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\n\n" +
			"dependency \"base\" {\n  config_path = \"${get_path_to_repo_root()}//environments/base/${path_relative_to_include()}\"\n}\n\n" +
			"inputs = {\n  chart_version = dependency.base.outputs.family.chart_version\n}\n"
		writing := writingConfig("${get_path_to_repo_root()}//stacks/base")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/root.hcl":            terragruntConfig("${get_path_to_repo_root()}//stacks/web", ""),
			"environments/web/dev/terragrunt.hcl":  leaf,
			"environments/base/dev/terragrunt.hcl": writing,
			"stacks/web/main.tf":                   chartModuleRelease(),
			"stacks/web/variables.tf":              rootVariable,
			"stacks/base/outputs.tf":               familyOutput("var.chart_version"),
			"stacks/base/variables.tf":             baseVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(writing, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/base/dev/terragrunt.hcl"))
	})

	t.Run("should follow a dependency whose source names a variant per cloud", func(t *testing.T) {
		t.Parallel()

		// given
		writing := writingConfig("${get_path_to_repo_root()}//stacks/base/${local.cloud}")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/terragrunt.hcl":  readingConfig("${get_path_to_repo_root()}//environments/base"),
			"environments/base/terragrunt.hcl": writing,
			"stacks/web/main.tf":               chartModuleRelease(),
			"stacks/web/variables.tf":          rootVariable,
			"stacks/base/east/outputs.tf":      familyOutput("var.chart_version"),
			"stacks/base/east/variables.tf":    baseVariables,
			"stacks/base/west/outputs.tf":      familyOutput("var.chart_version"),
			"stacks/base/west/variables.tf":    baseVariables,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, strings.Replace(writing, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "environments/base/terragrunt.hcl"))
	})
}

func TestApplyUpdatesReportsDependencyOutputsItCannotFollow(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		reading string
		output  string
		reason  string
	}{
		{
			name:    "should report an output whose value is a template",
			reading: readingConfig("${get_path_to_repo_root()}//environments/base"),
			output:  familyOutput(`"${var.chart_version}-rc"`),
			reason:  "the output `family` of `stacks/base` gives an expression rather than a variable",
		},
		{
			name:    "should report an output whose value is a function of a variable",
			reading: readingConfig("${get_path_to_repo_root()}//environments/base"),
			output:  familyOutput("lower(var.chart_version)"),
			reason:  "the output `family` of `stacks/base` gives an expression rather than a variable",
		},
		{
			name:    "should report an output that holds no such key",
			reading: readingConfig("${get_path_to_repo_root()}//environments/base"),
			output:  "output \"family\" {\n  value = {\n    other = var.other\n  }\n}\n",
			reason:  "the output `family` of `stacks/base` holds no `chart_version`",
		},
		{
			name:    "should report a dependency whose config_path is computed",
			reading: readingConfig("${get_path_to_repo_root()}//environments/${local.name}"),
			output:  familyOutput("var.chart_version"),
			reason:  "the `config_path` of the dependency `base` is computed",
		},
		{
			name:    "should report a dependency naming a directory with no configuration",
			reading: readingConfig("${get_path_to_repo_root()}//environments/missing"),
			output:  familyOutput("var.chart_version"),
			reason:  "the dependency `base` names `environments/missing`, which holds no configuration",
		},
		{
			name:    "should report an output no root module of the dependency declares",
			reading: readingConfig("${get_path_to_repo_root()}//environments/base"),
			output:  "output \"elsewhere\" {\n  value = var.chart_version\n}\n",
			reason:  "no root module of `environments/base` declares the output `family`",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given: an unrelated release moves, so that a pull request is opened
			writing := writingConfig("${get_path_to_repo_root()}//stacks/base")
			repoDir := writeRepository(t, map[string]string{
				"environments/web/terragrunt.hcl":  testCase.reading,
				"environments/base/terragrunt.hcl": writing,
				"modules/tools/main.tf":            literalRelease("other-chart", "1.0.0"),
				"stacks/web/main.tf":               chartModuleRelease(),
				"stacks/web/variables.tf":          rootVariable,
				"stacks/base/outputs.tf":           testCase.output,
				"stacks/base/variables.tf":         baseVariables,
			})
			index := publishing(map[string][]entities.ChartVersion{
				"example-chart": versions("1.2.0", "1.3.0"),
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
			assert.Equal(t, writing, readRepositoryFile(t, repoDir, "environments/base/terragrunt.hcl"))
			assert.Contains(
				t,
				result.PRDescription,
				"| `example-chart` | stacks/web/main.tf (`var.chart_version`) | — | — | "+
					"the Terragrunt input at `environments/web/terragrunt.hcl:10` reads a dependency output: "+testCase.reason+" |",
			)
		})
	}
}

func TestApplyUpdatesGuardsDependencyOutputs(t *testing.T) {
	t.Parallel()

	t.Run("should not move an input a computed source shares with a stack feeding another chart", func(t *testing.T) {
		t.Parallel()

		// given: the base configuration's source names every stack under stacks/, and api
		// installs other-chart from the same variable name the base stacks re-emit
		writing := writingConfig("${get_path_to_repo_root()}//stacks/${local.name}")
		repoDir := writeRepository(t, map[string]string{
			"environments/web/terragrunt.hcl":  readingConfig("${get_path_to_repo_root()}//environments/base"),
			"environments/base/terragrunt.hcl": writing,
			"modules/tools/main.tf":            literalRelease("third-chart", "3.0.0"),
			"stacks/web/main.tf":               chartModuleRelease(),
			"stacks/web/variables.tf":          rootVariable,
			"stacks/base/outputs.tf":           familyOutput("var.chart_version"),
			"stacks/base/variables.tf":         baseVariables,
			"stacks/api/main.tf": helmRelease("api", `"https://charts.example.com"`, `"other-chart"`,
				`var.chart_version`),
			"stacks/api/variables.tf": rootVariable,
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
		assert.Equal(t, writing, readRepositoryFile(t, repoDir, "environments/base/terragrunt.hcl"))
		assert.Contains(
			t,
			result.PRDescription,
			"| `example-chart` | stacks/web/main.tf (`var.chart_version`) | — | — | "+
				"the Terragrunt source at `environments/base/terragrunt.hcl:2` is computed and also names `stacks/api`, "+
				"whose `var.chart_version` is not known to feed the same chart |",
		)
	})
}
