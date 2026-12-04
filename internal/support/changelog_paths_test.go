package support_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/rios0rios0/autoupdate/internal/support"
)

func TestChangelogPaths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		scenario   string
		files      map[string]string
		changelogs []string
		others     []string
	}{
		{
			scenario:   "a repository keeping a Keep a Changelog file",
			files:      map[string]string{"CHANGELOG.md": "# Changelog\n"},
			changelogs: []string{"CHANGELOG.md"},
			others: []string{
				"docs/CHANGELOG.md", ".changes/unreleased/1-a.yaml", "environments/prod/terragrunt.hcl",
			},
		},
		{
			scenario:   "a repository filing chlog fragments",
			files:      map[string]string{".chlog.yaml": "changesDir: .changes\n"},
			changelogs: []string{"CHANGELOG.md", ".changes/unreleased/1796403512644898122-1af6.yaml"},
			others: []string{
				".changes/unreleased/nested/1-a.yaml", ".changes/1.0.0.md", ".chlog.yaml", "unreleased/1-a.yaml",
			},
		},
		{
			scenario:   "a repository filing chlog fragments in a directory of its own",
			files:      map[string]string{".chlog.yml": "changesDir: ./notes\nunreleasedDir: pending\n"},
			changelogs: []string{"notes/pending/1-a.yaml"},
			others:     []string{".changes/unreleased/1-a.yaml", "notes/1-a.yaml"},
		},
	}
	for _, tc := range cases {
		t.Run("should tell the changelog's files from the others in "+tc.scenario, func(t *testing.T) {
			t.Parallel()

			// given
			root := writeChlogRepo(t, tc.files)

			// when
			isChangelog := support.ChangelogPaths(root)

			// then
			for _, changelog := range tc.changelogs {
				assert.True(t, isChangelog(changelog), changelog)
			}
			for _, other := range tc.others {
				assert.False(t, isChangelog(other), other)
			}
		})
	}
}
