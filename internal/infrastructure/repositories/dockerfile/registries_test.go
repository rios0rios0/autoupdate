package dockerfile_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/dockerfile"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// errRegistryDown stands for a registry that cannot be asked.
var errRegistryDown = errors.New("registry unreachable")

// applyDockerfile writes content as the only Dockerfile of a fresh clone, runs the updater
// over it with images as its registry, and returns the result and the file as it is after.
func applyDockerfile(
	t *testing.T, images repositories.ImageManifestRepository, opts entities.UpdateOptions, content string,
) (*repositories.LocalUpdateResult, string, error) {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "Dockerfile")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	updater, ok := dockerfile.NewUpdaterRepositoryWithDeps(images).(repositories.LocalUpdater)
	require.True(t, ok)
	repo := entities.Repository{Organization: "example", Name: "app", DefaultBranch: "refs/heads/main"}
	result, err := updater.ApplyUpdates(t.Context(), dir, nil, repo, opts)

	after, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	return result, string(after), err
}

// refuseDockerHub makes any read of Docker Hub's tag API fail the test.
func refuseDockerHub(t *testing.T) func() {
	t.Helper()

	return dockerfile.SetFetchRegistryTagsFunc(
		func(_ context.Context, ref *dockerfile.ParsedImageRef) ([]dockerfile.RegistryTag, error) {
			t.Errorf("Docker Hub was asked for %s", ref.FullName())
			return nil, errRegistryDown
		},
	)
}

// TestApplyUpdatesOnAnyRegistry is sequential because it overrides a package-level function
// variable.
//
//nolint:paralleltest // package-level registry function is overridden
func TestApplyUpdatesOnAnyRegistry(t *testing.T) {
	t.Run("should move an image on another registry to its newest tag on the same minor", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags: map[string][]string{"ghcr.io/example/app": {"1.2.3", "1.2.4", "1.3.0", "2.0.0"}},
		}

		// when
		result, after, err := applyDockerfile(t, images, entities.UpdateOptions{},
			"FROM ghcr.io/example/app:1.2.3 AS build\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM ghcr.io/example/app:1.2.4 AS build\n", after)
		assert.Equal(t, "chore(deps): updated `ghcr.io/example/app` to `1.2.4`", result.PRTitle)
		assert.Empty(t, images.DigestLookups)
	})

	t.Run("should move the digest with the tag", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"quay.io/example/app": {"1.2.3", "1.2.4"}},
			Digests: map[string]string{"quay.io/example/app:1.2.4": newDigest},
		}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{},
			"FROM quay.io/example/app:1.2.3@"+oldDigest+"\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM quay.io/example/app:1.2.4@"+newDigest+"\n", after)
		assert.Equal(t, []string{"quay.io/example/app:1.2.4"}, images.DigestLookups)
	})

	t.Run("should move to a newer build of the same version and name both tags in full", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags: map[string][]string{"ghcr.io/cloudnative-pg/postgresql": {
				"18.7-202612210809-standard-trixie", "18.7-202612280809-standard-trixie",
				"18.7-202612290809-minimal-trixie", "18.7-standard-trixie",
			}},
			Digests: map[string]string{
				"ghcr.io/cloudnative-pg/postgresql:18.7-202612280809-standard-trixie": newDigest,
			},
		}

		// when
		result, after, err := applyDockerfile(t, images, entities.UpdateOptions{},
			"FROM ghcr.io/cloudnative-pg/postgresql:18.7-202612210809-standard-trixie@"+oldDigest+"\n")

		// then
		require.NoError(t, err)
		assert.Equal(t,
			"FROM ghcr.io/cloudnative-pg/postgresql:18.7-202612280809-standard-trixie@"+newDigest+"\n", after)
		assert.Equal(t, "chore/upgrade-postgresql-18.7-202612280809-standard-trixie", result.BranchName)
		assert.Equal(t, "chore(deps): upgraded `ghcr.io/cloudnative-pg/postgresql` from "+
			"`18.7-202612210809-standard-trixie` to `18.7-202612280809-standard-trixie`", result.CommitMessage)
		assert.Contains(t, result.PRDescription,
			"| 18.7-202612210809-standard-trixie | 18.7-202612280809-standard-trixie |")
	})

	t.Run("should leave a digest-pinned image whose new digest cannot be resolved", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		content := "FROM quay.io/example/app:1.2.3@" + oldDigest + "\n"
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:       map[string][]string{"quay.io/example/app": {"1.2.3", "1.2.4"}},
			Digests:    map[string]string{"quay.io/example/app:1.2.3": newDigest},
			DigestErrs: map[string]error{"quay.io/example/app:1.2.4": errRegistryDown},
		}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{}, content)

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Equal(t, content, after)
	})

	t.Run("should leave an image whose registry cannot be asked", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		content := "FROM ghcr.io/example/app:1.2.3\n"
		images := &repositorydoubles.StubImageRegistryRepository{
			Errs: map[string]error{"ghcr.io/example/app": errRegistryDown},
		}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{}, content)

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Equal(t, content, after)
	})

	t.Run("should keep a word prefix and the suffix the tag is written with", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"ghcr.io/example/app": {
				"bookworm-1.2.3", "bookworm-1.2.4", "bookworm-1.2.5-7.abc1234",
				"trixie-1.2.9", "bookworm-20240101", "1.2.8", "bookworm-2.0.0",
			},
		}}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{AllowMajorUpdates: true},
			"FROM ghcr.io/example/app:bookworm-1.2.3\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM ghcr.io/example/app:bookworm-2.0.0\n", after)
	})

	t.Run("should read an image under a mirror prefix from the registry it mirrors", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags: map[string][]string{"ghcr.io/example/app": {"1.2.3", "1.2.4"}},
		}
		opts := entities.UpdateOptions{ImageMirrors: []entities.ImageMirrorRule{
			{Prefix: "registry.example.com/cache/ghcr", Registry: "ghcr.io"},
		}}

		// when
		result, after, err := applyDockerfile(
			t,
			images,
			opts,
			"FROM registry.example.com/cache/ghcr/example/app:1.2.3\n",
		)

		// then
		require.NoError(t, err)
		assert.Equal(t, "chore/upgrade-app-1.2.4", result.BranchName)
		assert.Equal(t, "FROM registry.example.com/cache/ghcr/example/app:1.2.4\n", after)
		assert.Equal(t, []string{"ghcr.io/example/app"}, images.Lookups)
	})

	t.Run("should read a Docker Hub mirror through Docker Hub's tag API", func(t *testing.T) {
		// given
		var asked []string
		defer dockerfile.SetFetchTagsFunc(func(_ context.Context, ref *dockerfile.ParsedImageRef) ([]string, error) {
			asked = append(asked, ref.FullName())
			return []string{"1.36.0", "1.36.1"}, nil
		})()
		images := &repositorydoubles.StubImageRegistryRepository{}
		opts := entities.UpdateOptions{ImageMirrors: []entities.ImageMirrorRule{
			{Prefix: "registry.example.com/mirror/dockerhub", Registry: "docker.io"},
		}}

		// when
		_, after, err := applyDockerfile(t, images, opts,
			"FROM registry.example.com/mirror/dockerhub/library/busybox:1.36.0\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM registry.example.com/mirror/dockerhub/library/busybox:1.36.1\n", after)
		assert.Equal(t, []string{"busybox"}, asked)
		assert.Empty(t, images.Lookups)
	})
}

// TestApplyUpdatesRefreshesDigests is sequential because it overrides a package-level function
// variable.
//
//nolint:paralleltest // package-level registry function is overridden
func TestApplyUpdatesRefreshesDigests(t *testing.T) {
	t.Run("should move the digest of an unchanged tag on another registry", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.3"}},
			Digests: map[string]string{"ghcr.io/example/app:1.2.3": newDigest},
		}

		// when
		result, after, err := applyDockerfile(t, images, entities.UpdateOptions{},
			"FROM ghcr.io/example/app:1.2.3@"+oldDigest+"\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM ghcr.io/example/app:1.2.3@"+newDigest+"\n", after)
		assert.Equal(t, "chore/refresh-app-1.2.3-222222222222", result.BranchName)
		assert.Equal(t, "chore(deps): refreshed the digest of `ghcr.io/example/app:1.2.3`", result.PRTitle)
		assert.Contains(t, result.PRDescription, "1.2.3 (new digest)")
	})

	t.Run("should move the digest of an unchanged Docker Hub tag from its listing", func(t *testing.T) {
		// given
		defer dockerfile.SetFetchRegistryTagsFunc(registryReporting(map[string]string{"1.36.1": newDigest}))()
		images := &repositorydoubles.StubImageRegistryRepository{}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{},
			"FROM busybox:1.36.1@"+oldDigest+"\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM busybox:1.36.1@"+newDigest+"\n", after)
		assert.Empty(t, images.DigestLookups)
	})

	t.Run("should ask the registry for a Docker Hub digest its listing does not report", func(t *testing.T) {
		// given
		defer dockerfile.SetFetchTagsFunc(func(context.Context, *dockerfile.ParsedImageRef) ([]string, error) {
			return []string{"1.36.1"}, nil
		})()
		images := &repositorydoubles.StubImageRegistryRepository{
			Digests: map[string]string{"docker.io/library/busybox:stable": newDigest},
		}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{},
			"FROM busybox:stable@"+oldDigest+"\n")

		// then
		require.NoError(t, err)
		assert.Equal(t, "FROM busybox:stable@"+newDigest+"\n", after)
	})

	t.Run("should leave a digest the registry still serves or cannot resolve", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		content := "FROM ghcr.io/example/app:1.2.3@" + oldDigest + "\nFROM quay.io/example/app:latest@" + oldDigest + "\n"
		images := &repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.3"}},
			Digests: map[string]string{"ghcr.io/example/app:1.2.3": oldDigest},
		}

		// when
		_, after, err := applyDockerfile(t, images, entities.UpdateOptions{}, content)

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		assert.Equal(t, content, after)
		assert.Equal(t, []string{"ghcr.io/example/app"}, images.Lookups)
	})

	t.Run("should record a digest refreshed twice as one changelog entry", func(t *testing.T) {
		// given
		defer refuseDockerHub(t)()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"),
			[]byte("FROM ghcr.io/example/app:1.2.3@"+oldDigest+"\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "CHANGELOG.md"),
			[]byte("# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n"), 0o600))
		third := "sha256:3333333333333333333333333333333333333333333333333333333333333333"
		updater, ok := dockerfile.NewUpdaterRepositoryWithDeps(&repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.3"}},
			Digests: map[string]string{"ghcr.io/example/app:1.2.3": newDigest},
		}).(repositories.LocalUpdater)
		require.True(t, ok)
		later, laterOK := dockerfile.NewUpdaterRepositoryWithDeps(&repositorydoubles.StubImageRegistryRepository{
			Tags:    map[string][]string{"ghcr.io/example/app": {"1.2.3"}},
			Digests: map[string]string{"ghcr.io/example/app:1.2.3": third},
		}).(repositories.LocalUpdater)
		require.True(t, laterOK)
		repo := entities.Repository{Organization: "example", Name: "app"}

		// when
		_, firstErr := updater.ApplyUpdates(t.Context(), dir, nil, repo, entities.UpdateOptions{})
		_, secondErr := later.ApplyUpdates(t.Context(), dir, nil, repo, entities.UpdateOptions{})

		// then
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		changelog, err := os.ReadFile(filepath.Join(dir, "CHANGELOG.md"))
		require.NoError(t, err)
		assert.Contains(t, string(changelog), "- changed the Docker base image `ghcr.io/example/app` "+
			"from `1.2.3@sha256:111111111111` to `1.2.3@sha256:333333333333`\n")
		assert.Equal(t, 1, strings.Count(string(changelog), "ghcr.io/example/app"))
	})
}
