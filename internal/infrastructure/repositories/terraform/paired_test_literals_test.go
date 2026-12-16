package terraform_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/terraform"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// pinnedChartTest is a module test that asserts the chart version 1.2.0, next to literals
// that only resemble it.
const pinnedChartTest = `run "plan" {
  command = plan

  # pins 1.2.0
  assert {
    condition     = helm_release.example-chart.version == "1.2.0"
    error_message = "expected 1.2.0"
  }
  assert {
    condition     = !contains(["1.2.0-rc.1", "v1.2.0", "1.2.0.1", "11.2.0"], helm_release.example-chart.version)
    error_message = "wrong version"
  }
}
`

func TestApplyUpdatesMovesPairedTestLiterals(t *testing.T) {
	t.Parallel()

	t.Run("should move the identical literal in the module's tests and mocks and nothing else", func(t *testing.T) {
		t.Parallel()

		// given
		mock := "mock_resource \"helm_release\" {\n  defaults = {\n    version = \"1.2.0\"\n  }\n}\n"
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":                         literalRelease("example-chart", "1.2.0"),
			"modules/app/tests/smoke.tftest.hcl":          pinnedChartTest,
			"modules/app/tests/mocks/helm.tfmock.hcl":     mock,
			"modules/app/tests/fixture.hcl":               `version = "1.2.0"` + "\n",
			"modules/app/smoke.tftest.hcl":                pinnedChartTest,
			"modules/other/tests/smoke.tftest.hcl":        pinnedChartTest,
			"modules/app/examples/basic/main.tftest.hcl":  pinnedChartTest,
			"modules/other/main.tf":                       "locals {\n  unrelated = true\n}\n",
			"modules/app/tests/unchanged.tftest.hcl":      "run \"plan\" {\n  command = plan\n}\n",
			"modules/app/tests/nested/deeper.tftest.hcl":  pinnedChartTest,
			"modules/app/tests/nested/deeper.tfvars.json": `{"version": "1.2.0"}`,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		moved := strings.ReplaceAll(pinnedChartTest, `"1.2.0"`, `"1.3.0"`)
		assert.Contains(t, moved, `"1.2.0-rc.1", "v1.2.0", "1.2.0.1", "11.2.0"`)
		assert.Contains(t, moved, "# pins 1.2.0")
		assert.Equal(t, moved, readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"))
		assert.Equal(t, moved, readRepositoryFile(t, repoDir, "modules/app/tests/nested/deeper.tftest.hcl"))
		assert.Equal(t, strings.ReplaceAll(mock, `"1.2.0"`, `"1.3.0"`),
			readRepositoryFile(t, repoDir, "modules/app/tests/mocks/helm.tfmock.hcl"))
		assert.Equal(t, `version = "1.2.0"`+"\n", readRepositoryFile(t, repoDir, "modules/app/tests/fixture.hcl"))
		assert.JSONEq(
			t,
			`{"version": "1.2.0"}`,
			readRepositoryFile(t, repoDir, "modules/app/tests/nested/deeper.tfvars.json"),
		)
		assert.Equal(t, pinnedChartTest, readRepositoryFile(t, repoDir, "modules/app/smoke.tftest.hcl"))
		assert.Equal(t, pinnedChartTest, readRepositoryFile(t, repoDir, "modules/other/tests/smoke.tftest.hcl"))
		assert.Equal(t, pinnedChartTest, readRepositoryFile(t, repoDir, "modules/app/examples/basic/main.tftest.hcl"))
	})

	t.Run("should move the literal for a version a module's variable default holds", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":                chartModuleRelease(),
			"modules/app/variables.tf":           chartModuleVariables(`"1.2.0"`),
			"modules/app/tests/smoke.tftest.hcl": pinnedChartTest,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(t, chartModuleVariables(`"1.3.0"`), readRepositoryFile(t, repoDir, "modules/app/variables.tf"))
		assert.Equal(t, strings.ReplaceAll(pinnedChartTest, `"1.2.0"`, `"1.3.0"`),
			readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"))
	})

	t.Run("should move the literal in the tests of the module whose release reads the version", func(t *testing.T) {
		t.Parallel()

		// given: the release's module declares no default, and its only caller passes the version
		caller := moduleCallTo("app", "../../modules/app", `chart_version = "1.2.0"`)
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":                chartModuleRelease(),
			"modules/app/variables.tf":           "variable \"chart_version\" {\n  type = string\n}\n",
			"modules/app/tests/smoke.tftest.hcl": pinnedChartTest,
			"stacks/web/main.tf":                 caller,
			"stacks/web/tests/smoke.tftest.hcl":  pinnedChartTest,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		moved := strings.ReplaceAll(pinnedChartTest, `"1.2.0"`, `"1.3.0"`)
		assert.Equal(
			t,
			strings.Replace(caller, `"1.2.0"`, `"1.3.0"`, 1),
			readRepositoryFile(t, repoDir, "stacks/web/main.tf"),
		)
		assert.Equal(t, moved, readRepositoryFile(t, repoDir, "stacks/web/tests/smoke.tftest.hcl"))
		assert.Equal(t, moved, readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"))
	})

	t.Run("should move each literal once when one chart moves to the version another moves from", func(t *testing.T) {
		t.Parallel()

		// given
		releases := literalRelease("example-chart", "1.3.0") + literalRelease("other-chart", "1.4.0")
		test := "assert {\n  condition = helm_release.a.version == \"1.3.0\" && helm_release.b.version == \"1.4.0\"\n}\n"
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":                releases,
			"modules/app/tests/smoke.tftest.hcl": test,
		})
		index := publishing(map[string][]entities.ChartVersion{
			"example-chart": versions("1.3.0", "1.4.0"),
			"other-chart":   versions("1.4.0", "1.5.0"),
		})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		assert.Equal(
			t,
			"assert {\n  condition = helm_release.a.version == \"1.4.0\" && helm_release.b.version == \"1.5.0\"\n}\n",
			readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"),
		)
	})

	t.Run(
		"should move the literal when every pin of the module holding it moves to the same version",
		func(t *testing.T) {
			t.Parallel()

			// given
			releases := literalRelease("example-chart", "1.2.0") + literalRelease("other-chart", "1.2.0")
			repoDir := writeRepository(t, map[string]string{
				"modules/app/main.tf":                releases,
				"modules/app/tests/smoke.tftest.hcl": pinnedChartTest,
			})
			index := publishing(map[string][]entities.ChartVersion{
				"example-chart": versions("1.2.0", "1.3.0"),
				"other-chart":   versions("1.2.0", "1.3.0"),
			})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

			// then
			require.NoError(t, err)
			assert.Equal(t, strings.ReplaceAll(pinnedChartTest, `"1.2.0"`, `"1.3.0"`),
				readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"))
		},
	)
}

func TestApplyUpdatesLeavesAmbiguousTestLiterals(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		charts map[string][]entities.ChartVersion
	}{
		{
			name: "should leave the literal when another pin of the module holds it and does not move",
			charts: map[string][]entities.ChartVersion{
				"example-chart": versions("1.2.0", "1.3.0"),
				"other-chart":   versions("1.2.0"),
			},
		},
		{
			name: "should leave the literal when another pin of the module holding it moves elsewhere",
			charts: map[string][]entities.ChartVersion{
				"example-chart": versions("1.2.0", "1.3.0"),
				"other-chart":   versions("1.2.0", "1.4.0"),
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			releases := literalRelease("example-chart", "1.2.0") + literalRelease("other-chart", "1.2.0")
			repoDir := writeRepository(t, map[string]string{
				"modules/app/main.tf":                releases,
				"modules/app/tests/smoke.tftest.hcl": pinnedChartTest,
			})
			updater := terraform.NewUpdaterRepositoryWithChartsForTest(publishing(testCase.charts))

			// when
			_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(), withMajors(true))

			// then
			require.NoError(t, err)
			assert.Contains(t, readRepositoryFile(t, repoDir, "modules/app/main.tf"), `"1.3.0"`)
			assert.Equal(t, pinnedChartTest, readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"))
		})
	}
}

func TestApplyUpdatesScopesPairedTestLiterals(t *testing.T) {
	t.Parallel()

	t.Run("should leave a test file another pull request carries", func(t *testing.T) {
		t.Parallel()

		// given
		tests := entities.SeparatePullRequest{Name: "tests", Paths: []string{"modules/app/tests/**"}}
		repoDir := writeRepository(t, map[string]string{
			"modules/app/main.tf":                literalRelease("example-chart", "1.2.0"),
			"modules/app/tests/smoke.tftest.hcl": pinnedChartTest,
		})
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.ApplyUpdates(t.Context(), repoDir, noModuleSources(), consumerRepo(),
			entities.UpdateOptions{AllowMajorUpdates: true, PathScope: entities.NewPathScope(
				[]entities.SeparatePullRequest{tests}, "")})

		// then
		require.NoError(t, err)
		assert.Contains(t, readRepositoryFile(t, repoDir, "modules/app/main.tf"), `"1.3.0"`)
		assert.Equal(t, pinnedChartTest, readRepositoryFile(t, repoDir, "modules/app/tests/smoke.tftest.hcl"))
	})
}

func TestCreateUpdatePRsMovesPairedTestLiterals(t *testing.T) {
	t.Parallel()

	t.Run("should commit the module's tests with the pin it moves", func(t *testing.T) {
		t.Parallel()

		// given
		files := map[string]string{
			"modules/app/main.tf":                literalRelease("example-chart", "1.2.0"),
			"modules/app/tests/smoke.tftest.hcl": pinnedChartTest,
		}
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().
			WithFiles([]entities.File{{Path: "modules/app/main.tf"}, {Path: "modules/app/tests/smoke.tftest.hcl"}}).
			WithFileContents(files).
			WithPRExistsResult(false).
			WithExistingFiles(map[string]bool{}).
			BuildSpy()
		index := publishing(map[string][]entities.ChartVersion{"example-chart": versions("1.2.0", "1.3.0")})
		updater := terraform.NewUpdaterRepositoryWithChartsForTest(index)

		// when
		_, err := updater.CreateUpdatePRs(t.Context(), provider, consumerRepo(), withMajors(true))

		// then
		require.NoError(t, err)
		require.Len(t, provider.BranchInputs, 1)
		changes := make(map[string]string)
		for _, change := range provider.BranchInputs[0].Changes {
			changes[change.Path] = change.Content
		}
		assert.Equal(t, strings.ReplaceAll(pinnedChartTest, `"1.2.0"`, `"1.3.0"`),
			changes["modules/app/tests/smoke.tftest.hcl"])
		assert.Contains(t, changes["modules/app/main.tf"], `"1.3.0"`)
	})
}
