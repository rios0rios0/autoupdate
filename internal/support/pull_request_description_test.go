package support_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/support"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// azureDevOpsLimit is the length Azure DevOps refuses a pull request description beyond.
const azureDevOpsLimit = 4000

func utf16Units(text string) int {
	return len(utf16.Encode([]rune(text)))
}

// upgradeTable renders a Markdown table of rows upgrades, the shape the updaters list them in.
func upgradeTable(rows int) string {
	var sb strings.Builder
	sb.WriteString("## Summary\n\nThis PR upgrades the following Terraform dependencies:\n\n")
	sb.WriteString("| Name | Type | Current Version | New Version | File |\n")
	sb.WriteString("|------|------|-----------------|-------------|------|\n")
	for i := range rows {
		fmt.Fprintf(&sb,
			"| `module-%03d` | module | `1.0.%d` | `1.1.%d` | [main.tf](environments/stack-%03d/main.tf) |\n",
			i, i, i, i)
	}
	sb.WriteString("\n---\n*This PR was automatically created by autoupdate*\n")
	return sb.String()
}

func TestFitPullRequestDescription(t *testing.T) {
	t.Parallel()

	t.Run("should leave a description under the limit unchanged when the provider is Azure DevOps", func(t *testing.T) {
		t.Parallel()

		// given
		description := upgradeTable(5)

		// when
		fitted := support.FitPullRequestDescription("azuredevops", description)

		// then
		assert.Equal(t, description, fitted)
	})

	t.Run("should leave a long description unchanged when the provider has no such limit", func(t *testing.T) {
		t.Parallel()

		// given
		description := upgradeTable(200)

		// when
		fitted := support.FitPullRequestDescription("github", description)

		// then
		assert.Equal(t, description, fitted)
	})

	t.Run("should cut a long description below the limit on whole table rows when the provider is Azure DevOps",
		func(t *testing.T) {
			t.Parallel()

			// given
			description := upgradeTable(200)
			rows := strings.Split(description, "\n")

			// when
			fitted := support.FitPullRequestDescription("azuredevops", description)

			// then
			assert.Less(t, utf16Units(fitted), azureDevOpsLimit-50)
			assert.True(t, strings.HasPrefix(description, strings.SplitN(fitted, "\n\n---\n\n_This", 2)[0]))
			body, _, _ := strings.Cut(fitted, "\n\n---\n\n_This")
			for line := range strings.SplitSeq(body, "\n") {
				assert.Contains(t, rows, line, "every kept line is a whole line of the original")
			}
			assert.Contains(t, fitted, "Azure DevOps' 4,000-character limit")
			assert.Regexp(t, `\d+ more lines were left out, \d+ of them list or table entries`, fitted)
			assert.True(t, strings.HasSuffix(fitted, "The pull request's changed files show every update._"))
		})

	t.Run("should count the omitted entries when it cuts a list", func(t *testing.T) {
		t.Parallel()

		// given
		var sb strings.Builder
		sb.WriteString("## Summary\n\n")
		for i := range 400 {
			fmt.Fprintf(&sb, "- upgraded `dependency-%03d` to `2.0.%d`\n", i, i)
		}
		description := sb.String()

		// when
		fitted := support.FitPullRequestDescription("azuredevops", description)

		// then
		kept := strings.Count(fitted, "\n- upgraded")
		assert.Contains(t, fitted, fmt.Sprintf("%d of them list or table entries", 400-kept))
		assert.LessOrEqual(t, utf16Units(fitted), 3900)
	})

	t.Run("should not end inside a code block when the cut falls in one", func(t *testing.T) {
		t.Parallel()

		// given
		var sb strings.Builder
		sb.WriteString("## Summary\n\nIntro line\n\n```text\n")
		for i := range 300 {
			fmt.Fprintf(&sb, "output line %03d of the upgrade\n", i)
		}
		sb.WriteString("```\n")
		description := sb.String()

		// when
		fitted := support.FitPullRequestDescription("azuredevops", description)

		// then
		assert.NotContains(t, fitted, "```")
		assert.Contains(t, fitted, "Intro line")
		assert.LessOrEqual(t, utf16Units(fitted), 3900)
	})

	t.Run("should not leave a table header without rows when the cut falls under it", func(t *testing.T) {
		t.Parallel()

		// given
		// 3,500 units of prose, then a table whose header fits but whose first row does not
		description := strings.Repeat("- a line of prose that comes first\n", 100) +
			"| Name | Version |\n|------|---------|\n" +
			strings.Repeat("| `dependency` | `"+strings.Repeat("1", 280)+"` |\n", 10)

		// when
		fitted := support.FitPullRequestDescription("azuredevops", description)

		// then
		assert.NotContains(t, fitted, "| Name | Version |")
		assert.NotContains(t, fitted, "|------|")
		assert.Contains(t, fitted, "- a line of prose that comes first")
		assert.LessOrEqual(t, utf16Units(fitted), 3900)
	})

	t.Run("should count characters outside the basic plane as two units when it measures", func(t *testing.T) {
		t.Parallel()

		// given
		description := strings.Repeat("- \U0001F680 upgraded `dependency`\n", 300)

		// when
		fitted := support.FitPullRequestDescription("azuredevops", description)

		// then
		assert.LessOrEqual(t, utf16Units(fitted), 3900)
		assert.Contains(t, fitted, "Azure DevOps' 4,000-character limit")
	})
}

func TestOpenPullRequestFitsTheDescription(t *testing.T) {
	t.Parallel()

	repo := entities.Repository{Organization: "org", Name: "repo", DefaultBranch: "refs/heads/main"}

	t.Run("should send a description within the limit when the provider is Azure DevOps", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().WithProviderName("azuredevops").BuildSpy()
		spec := support.PullRequestSpec{
			LogPrefix:   "terraform",
			BranchName:  "chore/upgrade",
			Title:       "chore(deps): updated",
			Description: upgradeTable(200),
		}

		// when
		_, err := support.OpenPullRequest(t.Context(), provider, repo, entities.UpdateOptions{}, spec)

		// then
		require.NoError(t, err)
		require.Len(t, provider.PRInputs, 1)
		assert.Less(t, utf16Units(provider.PRInputs[0].Description), azureDevOpsLimit)
	})

	t.Run("should send the description whole when the provider is GitHub", func(t *testing.T) {
		t.Parallel()

		// given
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().WithProviderName("github").BuildSpy()
		spec := support.PullRequestSpec{
			LogPrefix:   "terraform",
			BranchName:  "chore/upgrade",
			Title:       "chore(deps): updated",
			Description: upgradeTable(200),
		}

		// when
		_, err := support.OpenPullRequest(t.Context(), provider, repo, entities.UpdateOptions{}, spec)

		// then
		require.NoError(t, err)
		require.Len(t, provider.PRInputs, 1)
		assert.Equal(t, spec.Description, provider.PRInputs[0].Description)
	})
}
