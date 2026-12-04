package entities_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

// environmentsEntry is the entry most of these tests split a repository with.
func environmentsEntry() entities.SeparatePullRequest {
	return entities.SeparatePullRequest{
		Name:         "environments",
		Paths:        []string{"environments/**"},
		Repositories: nil,
	}
}

func TestValidateSeparatePullRequests(t *testing.T) {
	t.Parallel()

	t.Run("should accept no entries at all", func(t *testing.T) {
		t.Parallel()

		// given
		var entries []entities.SeparatePullRequest

		// when
		err := entities.ValidateSeparatePullRequests(entries)

		// then
		require.NoError(t, err)
	})

	t.Run("should accept entries with distinct names, paths and repository patterns", func(t *testing.T) {
		t.Parallel()

		// given
		entries := []entities.SeparatePullRequest{
			environmentsEntry(),
			{
				Name:         "ci.workflows_2",
				Paths:        []string{".github/workflows/*.yaml"},
				Repositories: []string{"org/infra-*"},
			},
		}

		// when
		err := entities.ValidateSeparatePullRequests(entries)

		// then
		require.NoError(t, err)
	})

	rejected := []struct {
		scenario string
		entry    entities.SeparatePullRequest
	}{
		{"the name is empty", entities.SeparatePullRequest{Name: "", Paths: []string{"a/**"}, Repositories: nil}},
		{"the name has an uppercase letter", entities.SeparatePullRequest{
			Name: "Environments", Paths: []string{"a/**"}, Repositories: nil,
		}},
		{"the name holds a slash", entities.SeparatePullRequest{
			Name: "deploy/prod", Paths: []string{"a/**"}, Repositories: nil,
		}},
		{"the name starts with a separator", entities.SeparatePullRequest{
			Name: "-prod", Paths: []string{"a/**"}, Repositories: nil,
		}},
		{"the name doubles a separator", entities.SeparatePullRequest{
			Name: "prod--eu", Paths: []string{"a/**"}, Repositories: nil,
		}},
		{"the name is longer than a branch should carry", entities.SeparatePullRequest{
			Name: strings.Repeat("a", 41), Paths: []string{"a/**"}, Repositories: nil,
		}},
		{"the entry names no paths", entities.SeparatePullRequest{Name: "prod", Paths: nil, Repositories: nil}},
		{
			"a path pattern is empty",
			entities.SeparatePullRequest{Name: "prod", Paths: []string{"  "}, Repositories: nil},
		},
		{"a path pattern is malformed", entities.SeparatePullRequest{
			Name: "prod", Paths: []string{"environments/[prod"}, Repositories: nil,
		}},
		{"a repositories pattern is malformed", entities.SeparatePullRequest{
			Name: "prod", Paths: []string{"a/**"}, Repositories: []string{"org/[infra"},
		}},
	}
	for _, tc := range rejected {
		t.Run("should reject an entry when "+tc.scenario, func(t *testing.T) {
			t.Parallel()

			// given
			entries := []entities.SeparatePullRequest{tc.entry}

			// when
			err := entities.ValidateSeparatePullRequests(entries)

			// then
			require.ErrorIs(t, err, entities.ErrInvalidSeparatePullRequest)
			assert.Contains(t, err.Error(), "separate_pull_requests[0]")
		})
	}

	t.Run("should reject two entries with the same name", func(t *testing.T) {
		t.Parallel()

		// given -- both would push to one branch
		entries := []entities.SeparatePullRequest{
			environmentsEntry(),
			{Name: "environments", Paths: []string{"deploy/**"}, Repositories: nil},
		}

		// when
		err := entities.ValidateSeparatePullRequests(entries)

		// then
		require.ErrorIs(t, err, entities.ErrInvalidSeparatePullRequest)
		assert.Contains(t, err.Error(), "separate_pull_requests[1]")
	})

	t.Run("should reject more entries than a run opens pull requests for", func(t *testing.T) {
		t.Parallel()

		// given
		entries := make([]entities.SeparatePullRequest, 0, entities.MaxSeparatePullRequests+1)
		for i := range entities.MaxSeparatePullRequests + 1 {
			entries = append(entries, entities.SeparatePullRequest{
				Name: "part" + strings.Repeat("x", i), Paths: []string{"a/**"}, Repositories: nil,
			})
		}

		// when
		err := entities.ValidateSeparatePullRequests(entries)

		// then
		require.ErrorIs(t, err, entities.ErrInvalidSeparatePullRequest)
	})
}

func TestSeparatePullRequestCovers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		scenario string
		path     string
		covered  bool
	}{
		{"a file directly under the directory", "environments/prod.hcl", true},
		{"a file deep under the directory", "environments/prod/eu/terragrunt.hcl", true},
		{"a path the forge lists with a leading slash", "/environments/prod/terragrunt.hcl", true},
		{"a path walked on Windows", `environments\prod\terragrunt.hcl`, true},
		{"a file outside the directory", "modules/app/main.tf", false},
		{"a file whose directory only starts with the same name", "environments-old/prod.hcl", false},
	}
	for _, tc := range cases {
		t.Run("should decide "+tc.scenario, func(t *testing.T) {
			t.Parallel()

			// given
			entry := environmentsEntry()

			// when
			covered := entry.Covers(tc.path)

			// then
			assert.Equal(t, tc.covered, covered)
		})
	}
}

func TestSeparatePullRequestsFor(t *testing.T) {
	t.Parallel()

	t.Run("should return the entries whose repositories match, in configuration order", func(t *testing.T) {
		t.Parallel()

		// given
		settings := &entities.Settings{SeparatePullRequests: []entities.SeparatePullRequest{
			{Name: "everywhere", Paths: []string{"deploy/**"}, Repositories: nil},
			{Name: "infra", Paths: []string{"environments/**"}, Repositories: []string{"org/infra-*"}},
			{Name: "elsewhere", Paths: []string{"other/**"}, Repositories: []string{"org/apps-*"}},
		}}
		repo := entities.Repository{Organization: "org", Name: "infra-live"}

		// when
		applying := entities.SeparatePullRequestsFor(settings, repo)

		// then
		names := make([]string, 0, len(applying))
		for _, entry := range applying {
			names = append(names, entry.Name)
		}
		assert.Equal(t, []string{"everywhere", "infra"}, names)
	})

	t.Run("should return nothing without settings", func(t *testing.T) {
		t.Parallel()

		// given
		repo := entities.Repository{Organization: "org", Name: "infra-live"}

		// when
		applying := entities.SeparatePullRequestsFor(nil, repo)

		// then
		assert.Empty(t, applying)
	})
}

func TestSeparatePullRequestDirectoryPatterns(t *testing.T) {
	t.Parallel()

	t.Run("should return only the patterns without a wildcard, normalized", func(t *testing.T) {
		t.Parallel()

		// given
		entry := entities.SeparatePullRequest{
			Name:         "environments",
			Paths:        []string{"environments", "/deploy/", "environments/**", "stacks/*.hcl", "env[12]"},
			Repositories: nil,
		}

		// when
		literal := entry.DirectoryPatterns()

		// then
		assert.Equal(t, []string{"environments", "deploy"}, literal)
	})
}

func TestPathScope(t *testing.T) {
	t.Parallel()

	files := []string{
		"modules/app/main.tf",
		"environments/prod/terragrunt.hcl",
		"environments/prod/data/terragrunt.hcl",
		"deploy/values.yaml",
	}

	t.Run("should include every file in its zero value", func(t *testing.T) {
		t.Parallel()

		// given
		var scope entities.PathScope

		// when
		included := scope.Filter(files)

		// then
		assert.Equal(t, files, included)
		assert.True(t, scope.IsWholeRepository())
		assert.Empty(t, scope.Name())
	})

	t.Run("should give the main pull request every file no entry covers", func(t *testing.T) {
		t.Parallel()

		// given
		scope := entities.NewPathScope([]entities.SeparatePullRequest{environmentsEntry()}, "")

		// when
		included := scope.Filter(files)

		// then
		assert.Equal(t, []string{"modules/app/main.tf", "deploy/values.yaml"}, included)
		assert.False(t, scope.IsWholeRepository())
	})

	t.Run("should give a separate pull request only the files its entry covers", func(t *testing.T) {
		t.Parallel()

		// given
		scope := entities.NewPathScope([]entities.SeparatePullRequest{environmentsEntry()}, "environments")

		// when
		included := scope.Filter(files)

		// then
		assert.Equal(t, []string{"environments/prod/terragrunt.hcl", "environments/prod/data/terragrunt.hcl"}, included)
		assert.Equal(t, "environments", scope.Name())
	})

	t.Run("should give a file two entries cover to the first of them", func(t *testing.T) {
		t.Parallel()

		// given
		separate := []entities.SeparatePullRequest{
			{Name: "data", Paths: []string{"environments/*/data/**"}, Repositories: nil},
			environmentsEntry(),
		}
		dataScope := entities.NewPathScope(separate, "data")
		environmentsScope := entities.NewPathScope(separate, "environments")
		mainScope := entities.NewPathScope(separate, "")

		// when
		data := dataScope.Filter(files)
		environments := environmentsScope.Filter(files)
		rest := mainScope.Filter(files)

		// then every file belongs to exactly one pull request
		assert.Equal(t, []string{"environments/prod/data/terragrunt.hcl"}, data)
		assert.Equal(t, []string{"environments/prod/terragrunt.hcl"}, environments)
		assert.Equal(t, []string{"modules/app/main.tf", "deploy/values.yaml"}, rest)
	})
}

func TestSeparatePullRequestsLayering(t *testing.T) {
	t.Parallel()

	t.Run("should read the entries from the operator's configuration", func(t *testing.T) {
		t.Parallel()

		// given -- the operator's layer is decoded strictly, so the key must be in its schema
		layer := operatorLayer("separate_pull_requests:\n" +
			"  - name: environments\n" +
			"    paths: ['environments/**']\n" +
			"    repositories: ['org/infra-*']\n")

		// when
		settings, err := entities.ApplyLayer(&entities.Settings{}, layer) //nolint:exhaustruct // layers fill it

		// then
		require.NoError(t, err)
		assert.Equal(t, []entities.SeparatePullRequest{{
			Name:         "environments",
			Paths:        []string{"environments/**"},
			Repositories: []string{"org/infra-*"},
		}}, settings.SeparatePullRequests)
	})

	t.Run("should let a repository's own file split its pull request", func(t *testing.T) {
		t.Parallel()

		// given
		config, err := entities.ParseRepoConfig([]byte("separate_pull_requests:\n" +
			"  - name: environments\n" +
			"    paths: ['environments/**']\n"))
		require.NoError(t, err)

		// when
		settings, err := entities.ApplyRepoOverlay(&entities.Settings{}, config) //nolint:exhaustruct // layers fill it

		// then
		require.NoError(t, err)
		assert.Equal(t, []entities.SeparatePullRequest{environmentsEntry()}, settings.SeparatePullRequests)
	})

	t.Run("should let a repository's own file turn the operator's entries off", func(t *testing.T) {
		t.Parallel()

		// given
		base := &entities.Settings{ //nolint:exhaustruct // only this key
			SeparatePullRequests: []entities.SeparatePullRequest{environmentsEntry()},
		}
		config, err := entities.ParseRepoConfig([]byte("separate_pull_requests: []\n"))
		require.NoError(t, err)

		// when
		settings, err := entities.ApplyRepoOverlay(base, config)

		// then
		require.NoError(t, err)
		assert.Empty(t, settings.SeparatePullRequests)
		assert.Len(t, base.SeparatePullRequests, 1, "the operator's settings must not be written through")
	})

	t.Run("should ignore unusable entries from a repository and keep the rest of its file", func(t *testing.T) {
		t.Parallel()

		// given -- nothing validates a restricted layer once it is folded, so the entries are
		// checked as they are applied
		base := &entities.Settings{ //nolint:exhaustruct // only this key
			SeparatePullRequests: []entities.SeparatePullRequest{environmentsEntry()},
		}
		config, err := entities.ParseRepoConfig([]byte("allow_major_updates: false\n" +
			"separate_pull_requests:\n" +
			"  - name: Not A Branch\n" +
			"    paths: ['deploy/**']\n"))
		require.NoError(t, err)

		// when
		settings, err := entities.ApplyRepoOverlay(base, config)

		// then
		require.NoError(t, err)
		assert.Equal(t, []entities.SeparatePullRequest{environmentsEntry()}, settings.SeparatePullRequests)
		assert.False(t, entities.MajorUpdatesAllowed(settings))
	})

	t.Run("should refuse an operator's configuration holding an unusable entry", func(t *testing.T) {
		t.Parallel()

		// given
		settings := &entities.Settings{ //nolint:exhaustruct // only this key
			SeparatePullRequests: []entities.SeparatePullRequest{{Name: "", Paths: nil, Repositories: nil}},
		}

		// when
		err := entities.ValidateSettings(settings, false)

		// then
		require.ErrorIs(t, err, entities.ErrInvalidSeparatePullRequest)
	})
}
