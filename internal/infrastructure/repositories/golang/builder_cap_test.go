package golang_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/golang"
	"github.com/rios0rios0/autoupdate/test/infrastructure/gitrepo"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// staticTagLister returns a lister answering tags, counting how often it is asked.
func staticTagLister(tags []string, calls *int) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) {
		*calls++
		return tags, nil
	}
}

func TestCapGoVersionToBuilders(t *testing.T) {
	t.Parallel()

	t.Run("should keep the target when the exact builder tag is published", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.4-alpine3.23 AS builder\n")
		calls := 0
		lister := staticTagLister([]string{"1.27.4-alpine3.23", "1.27.5-alpine3.23"}, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.5", got)
	})

	t.Run("should keep the target when a newer Alpine release carries it", func(t *testing.T) {
		t.Parallel()

		// given — 1.27.5 was never published for alpine3.23, only for newer releases
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.4-alpine3.23 AS builder\n")
		calls := 0
		lister := staticTagLister([]string{"1.27.4-alpine3.23", "1.27.5-alpine3.24", "1.27.5-alpine3.25"}, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.5", got)
	})

	t.Run("should cap at the pinned builder when no tag of its family has the target", func(t *testing.T) {
		t.Parallel()

		// given — only a lower patch exists for any alpine3.N
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.4-alpine3.23 AS builder\n")
		calls := 0
		lister := staticTagLister([]string{"1.27.4-alpine3.23", "1.27.4-alpine3.24", "1.27.5"}, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.4", got)
	})

	t.Run("should cap at the lowest of several blocked builders", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.4-bookworm AS builder\n")
		writeFile(t, repoDir, "worker.Dockerfile", "FROM golang:1.27.2-bookworm\nFROM golang:1.27.4\n")
		calls := 0
		lister := staticTagLister([]string{"1.27.4-bookworm", "1.27.2-bookworm", "1.27.5", "1.27.5-trixie"}, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.2", got)
	})

	t.Run("should cap a floating minor pin at the newest patch it ships", func(t *testing.T) {
		t.Parallel()

		// given — `1.27-alpine3.23` ships 1.27.4, the newest alpine3.23 patch
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27-alpine3.23\n")
		calls := 0
		lister := staticTagLister(
			[]string{"1.27-alpine3.23", "1.27.4-alpine3.23", "1.27.3-alpine3.23", "1.26.9-alpine3.23"},
			&calls,
		)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.4", got)
	})

	t.Run("should judge every builder again against a lowered cap", func(t *testing.T) {
		t.Parallel()

		// given — alpine3.23 has the latest Go but not the version bookworm caps it to
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.2-bookworm AS a\nFROM golang:1.27.1-alpine3.23 AS b\n")
		calls := 0
		lister := staticTagLister(
			[]string{"1.27.2-bookworm", "1.27.1-alpine3.23", "1.27.5-alpine3.23", "1.27.5-trixie"}, &calls,
		)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then — 1.27.2 would leave the alpine builder on 1.27.1, below the directive
		assert.Equal(t, "1.27.1", got)
		assert.Equal(t, 1, calls, "the tag list must be fetched once")
	})

	t.Run("should cap a floating minor pin at its first release when no patch is listed", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27-bookworm\n")
		calls := 0
		lister := staticTagLister([]string{"1.27-bookworm", "1.27.5"}, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then — a full version, never a two-part go directive
		assert.Equal(t, "1.27.0", got)
	})

	t.Run("should not cap for builders the rewrite never touches", func(t *testing.T) {
		t.Parallel()

		// given — digest-pinned, unversioned and registry-qualified clauses
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile",
			"FROM golang:1.27.4-alpine3.23@sha256:0123456789abcdef AS a\n"+
				"FROM golang:alpine AS b\n"+
				"FROM ghcr.io/acme/golang:1.27.4 AS c\n")
		calls := 0
		lister := staticTagLister([]string{"1.27.4-alpine3.23"}, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.5", got)
	})

	t.Run("should not cap for a builder already at or above the target", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.6-bookworm\n")
		calls := 0
		lister := staticTagLister(nil, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.5", got)
	})

	t.Run("should not fetch tags when no Dockerfile references golang", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM alpine:3.21\n")
		calls := 0
		lister := staticTagLister(nil, &calls)

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.5", got)
		assert.Zero(t, calls, "tag list must be fetched lazily")
	})

	t.Run("should cap at the pinned builder when the tag list cannot be fetched", func(t *testing.T) {
		t.Parallel()

		// given — nothing can be verified, so the builder is assumed to stay where it is
		repoDir := t.TempDir()
		writeFile(t, repoDir, "Dockerfile", "FROM golang:1.27.4-alpine3.23\n")
		lister := func(context.Context) ([]string, error) {
			return nil, errors.New("docker hub unavailable")
		}

		// when
		got := golang.CapGoVersionToBuilders(context.Background(), repoDir, "1.27.5", lister)

		// then
		assert.Equal(t, "1.27.4", got)
	})
}

func TestApplyUpdatesBuilderImage(t *testing.T) {
	t.Parallel()

	t.Run("should not raise the go directive past a builder image that cannot follow it", func(t *testing.T) {
		t.Parallel()

		// given — no 1.27.5 tag for bookworm, and bookworm has no family to move within
		dockerfile := "FROM golang:1.27.4-bookworm AS builder\n"
		root := gitrepo.New(t, map[string]string{
			"go.mod":     "module example.com/app\n\ngo 1.27.4\n",
			"Dockerfile": dockerfile,
		})
		runner := repositorydoubles.NewFakeUpgradeRunner(nil, "GO_VERSION_UPDATED=false\n")
		calls := 0
		updater := golang.NewUpdaterRepositoryWithGolangTagsForTest(
			&repositorydoubles.StubVersionFetcher{Version: "1.27.5"}, runner,
			staticTagLister([]string{"1.27.4-bookworm", "1.27.5", "1.27.5-trixie"}, &calls),
		)
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().BuildSpy()

		// when
		_, err := updater.ApplyUpdates(t.Context(), root, provider,
			entities.Repository{Organization: "org", Name: "repo"}, entities.UpdateOptions{})

		// then
		require.ErrorIs(t, err, repositories.ErrNoUpdatesNeeded)
		require.Len(t, runner.Calls, 1)
		assert.Contains(t, runner.Calls[0].Opts.Env, "GO_VERSION=1.27.4")
		assert.NotContains(t, runner.Calls[0].Opts.Env, "GO_VERSION=1.27.5")
		assert.Equal(t, dockerfile, readFile(t, root, "Dockerfile"))
	})

	t.Run("should move the builder to a newer Alpine release carrying the new go directive", func(t *testing.T) {
		t.Parallel()

		// given — the reported case: 1.27.5 published for alpine3.24 and alpine3.25, not alpine3.23
		root := gitrepo.New(t, map[string]string{
			"go.mod":     "module example.com/app\n\ngo 1.27.4\n",
			"Dockerfile": "FROM golang:1.27.4-alpine3.23 AS builder\n",
		})
		runner := repositorydoubles.NewFakeUpgradeRunner(
			map[string]string{"go.mod": "module example.com/app\n\ngo 1.27.5\n"},
			"GO_VERSION_UPDATED=true\n",
		)
		calls := 0
		updater := golang.NewUpdaterRepositoryWithGolangTagsForTest(
			&repositorydoubles.StubVersionFetcher{Version: "1.27.5"}, runner,
			staticTagLister([]string{"1.27.4-alpine3.23", "1.27.5-alpine3.24", "1.27.5-alpine3.25"}, &calls),
		)
		provider := repositorydoubles.NewSpyProviderRepositoryBuilder().BuildSpy()

		// when
		result, err := updater.ApplyUpdates(t.Context(), root, provider,
			entities.Repository{Organization: "org", Name: "repo"}, entities.UpdateOptions{})

		// then
		require.NoError(t, err)
		require.Len(t, runner.Calls, 1)
		assert.Contains(t, runner.Calls[0].Opts.Env, "GO_VERSION=1.27.5")
		assert.Equal(t, "FROM golang:1.27.5-alpine3.25 AS builder\n", readFile(t, root, "Dockerfile"))
		assert.Contains(t, result.CommitMessage, "`1.27.5`")
		assert.Equal(t, 1, calls, "the tag list must be fetched once per run")
	})
}
