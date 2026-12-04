package helmchart_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/helmchart"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/ociregistry"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

const (
	chartName = "example-chart"
	indexPath = "/charts/index.yaml"

	// exampleIndex publishes two charts. The releases of example-chart list dependencies
	// whose own `version` keys are not versions of the chart.
	exampleIndex = `apiVersion: v1
entries:
  example-chart:
    - apiVersion: v2
      name: example-chart
      version: 1.3.0
      appVersion: "2.1.0"
      created: "2026-10-01T00:00:00Z"
      dependencies:
        - name: subchart
          version: 9.9.9
          repository: https://charts.example.com
      urls:
        - https://charts.example.com/example-chart-1.3.0.tgz
    - apiVersion: v2
      name: example-chart
      version: 1.2.0
      appVersion: "2.0.0"
      created: "2026-09-01T00:00:00Z"
  other-chart:
    - apiVersion: v2
      name: other-chart
      version: 0.4.0
      appVersion: v0.4.0
generated: "2026-10-01T00:00:00Z"
`
)

// exampleVersions are the versions of example-chart exampleIndex publishes.
func exampleVersions() []entities.ChartVersion {
	return []entities.ChartVersion{{Version: "1.3.0", AppVersion: "2.1.0"}, {Version: "1.2.0", AppVersion: "2.0.0"}}
}

// serveIndex answers document for the index at indexPath, counting the requests for it.
func serveIndex(document string, requests *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != indexPath {
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		_, _ = w.Write([]byte(document))
	})
}

// newChartRepository starts a TLS server answering with handler, and returns a reader
// trusting it and the URL of the repository it serves.
func newChartRepository(t *testing.T, handler http.Handler) (*helmchart.IndexRepository, string) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	return helmchart.NewIndexRepositoryWithDeps(server.Client(), &repositorydoubles.StubImageRegistryRepository{}),
		server.URL + "/charts"
}

func TestListChartVersions(t *testing.T) {
	t.Parallel()

	t.Run("should list every version of the chart with the application version it deploys", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))

		// when
		versions, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.NoError(t, err)
		assert.ElementsMatch(t, exampleVersions(), versions)
	})

	t.Run("should find the index of a repository written with a trailing slash", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))

		// when
		versions, err := index.ListChartVersions(t.Context(), repositoryURL+"/", chartName)

		// then
		require.NoError(t, err)
		assert.ElementsMatch(t, exampleVersions(), versions)
	})

	t.Run("should answer no version for a chart the repository does not publish", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))

		// when
		versions, err := index.ListChartVersions(t.Context(), repositoryURL, "missing-chart")

		// then
		require.NoError(t, err)
		assert.Empty(t, versions)
	})

	t.Run("should follow a redirect to another HTTPS address", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		mirror := httptest.NewTLSServer(serveIndex(exampleIndex, &requests))
		t.Cleanup(mirror.Close)
		index, repositoryURL := newChartRepository(t, http.RedirectHandler(mirror.URL+indexPath, http.StatusFound))

		// when
		versions, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.NoError(t, err)
		assert.ElementsMatch(t, exampleVersions(), versions)
		assert.Equal(t, int32(1), requests.Load())
	})

	t.Run("should refuse a redirect to plain HTTP", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		plain := httptest.NewServer(serveIndex(exampleIndex, &requests))
		t.Cleanup(plain.Close)
		index, repositoryURL := newChartRepository(t, http.RedirectHandler(plain.URL+indexPath, http.StatusFound))

		// when
		versions, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.ErrorIs(t, err, helmchart.ErrUnreadableIndex)
		assert.Empty(t, versions)
		assert.Equal(t, int32(0), requests.Load())
	})

	t.Run("should refuse an index larger than its limit", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))
		index = helmchart.WithIndexLimit(index, int64(len(exampleIndex)-1))

		// when
		_, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.ErrorIs(t, err, helmchart.ErrUnreadableIndex)
	})

	t.Run("should refuse a page that is not an index", func(t *testing.T) {
		t.Parallel()

		for _, page := range []string{"<html><body>Not found</body></html>", "entries: {}\n"} {
			// given
			var requests atomic.Int32
			index, repositoryURL := newChartRepository(t, serveIndex(page, &requests))

			// when
			_, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

			// then
			require.ErrorIs(t, err, helmchart.ErrUnreadableIndex, page)
		}
	})

	t.Run("should report a repository that answers with an error", func(t *testing.T) {
		t.Parallel()

		// given
		index, repositoryURL := newChartRepository(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))

		// when
		_, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.ErrorIs(t, err, helmchart.ErrUnreadableIndex)
	})

	t.Run("should refuse a repository that is neither https:// nor oci://", func(t *testing.T) {
		t.Parallel()

		// given
		index := helmchart.NewIndexRepository()

		// when
		_, err := index.ListChartVersions(t.Context(), "http://charts.example.com", chartName)

		// then
		require.ErrorIs(t, err, helmchart.ErrUnsupportedRepository)
	})
}

func TestListChartVersionsReadsEachRepositoryOnce(t *testing.T) {
	t.Parallel()

	t.Run("should read an index once for every chart it publishes", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))

		// when
		first, firstErr := index.ListChartVersions(t.Context(), repositoryURL, chartName)
		second, secondErr := index.ListChartVersions(t.Context(), repositoryURL+"/", "other-chart")

		// then
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assert.Len(t, first, 2)
		assert.Equal(t, []entities.ChartVersion{{Version: "0.4.0", AppVersion: "v0.4.0"}}, second)
		assert.Equal(t, int32(1), requests.Load())
	})

	t.Run("should read an index once for callers asking at the same time", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))
		const callers = 8
		results := make([][]entities.ChartVersion, callers)
		errs := make([]error, callers)

		// when
		var wg sync.WaitGroup
		for caller := range callers {
			wg.Go(func() {
				results[caller], errs[caller] = index.ListChartVersions(t.Context(), repositoryURL, chartName)
			})
		}
		wg.Wait()

		// then
		for caller := range callers {
			require.NoError(t, errs[caller])
			assert.ElementsMatch(t, exampleVersions(), results[caller])
		}
		assert.Equal(t, int32(1), requests.Load())
	})

	t.Run("should not ask again a repository that could not be read", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))

		// when
		_, firstErr := index.ListChartVersions(t.Context(), repositoryURL, chartName)
		_, secondErr := index.ListChartVersions(t.Context(), repositoryURL, "other-chart")

		// then
		require.ErrorIs(t, firstErr, helmchart.ErrUnreadableIndex)
		require.ErrorIs(t, secondErr, helmchart.ErrUnreadableIndex)
		assert.Equal(t, int32(1), requests.Load())
	})

	t.Run("should read again a repository whose first reader gave up", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		index, repositoryURL := newChartRepository(t, serveIndex(exampleIndex, &requests))
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()

		// when
		_, abandonedErr := index.ListChartVersions(cancelled, repositoryURL, chartName)
		versions, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.ErrorIs(t, abandonedErr, context.Canceled)
		require.NoError(t, err)
		assert.ElementsMatch(t, exampleVersions(), versions)
	})
}

func TestListChartVersionsFromOCIRegistry(t *testing.T) {
	t.Parallel()

	t.Run("should read the versions from the chart's tags, `_` read back as `+`", func(t *testing.T) {
		t.Parallel()

		// given
		registry := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"registry.example.com/charts/example-chart": {"1.2.0", "1.3.0_build.5"},
		}}
		index := helmchart.NewIndexRepositoryWithDeps(http.DefaultClient, registry)

		// when
		versions, err := index.ListChartVersions(t.Context(), "oci://registry.example.com/charts", chartName)

		// then
		require.NoError(t, err)
		assert.Equal(t, []entities.ChartVersion{{Version: "1.2.0"}, {Version: "1.3.0+build.5"}}, versions)
		assert.Equal(t, []string{"registry.example.com/charts/example-chart"}, registry.Lookups)
	})

	t.Run("should ask a registry once for each chart", func(t *testing.T) {
		t.Parallel()

		// given
		registry := &repositorydoubles.StubImageRegistryRepository{Tags: map[string][]string{
			"registry.example.com/example-chart": {"1.2.0"},
		}}
		index := helmchart.NewIndexRepositoryWithDeps(http.DefaultClient, registry)

		// when
		_, firstErr := index.ListChartVersions(t.Context(), "oci://registry.example.com", chartName)
		_, secondErr := index.ListChartVersions(t.Context(), "oci://registry.example.com/", chartName)

		// then
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assert.Equal(t, []string{"registry.example.com/example-chart"}, registry.Lookups)
	})

	t.Run("should report a registry that cannot be asked", func(t *testing.T) {
		t.Parallel()

		// given
		registry := &repositorydoubles.StubImageRegistryRepository{Errs: map[string]error{
			"registry.example.com/charts/example-chart": assert.AnError,
		}}
		index := helmchart.NewIndexRepositoryWithDeps(http.DefaultClient, registry)

		// when
		_, err := index.ListChartVersions(t.Context(), "oci://registry.example.com/charts", chartName)

		// then
		require.ErrorIs(t, err, helmchart.ErrUnreadableIndex)
	})

	t.Run("should ask a chart's registry without any credential", func(t *testing.T) {
		t.Parallel()

		// given
		var authorizations atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				authorizations.Add(1)
			}
			if r.URL.Path != "/v2/charts/example-chart/tags/list" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"charts/example-chart","tags":["1.2.0","1.3.0"]}`))
		}))
		t.Cleanup(server.Close)
		registry := ociregistry.NewRegistryRepositoryWithDeps(server.Client(), helmchart.AnonymousCredentials())
		index := helmchart.NewIndexRepositoryWithDeps(server.Client(), registry)
		repositoryURL := "oci://" + strings.TrimPrefix(server.URL, "https://") + "/charts"

		// when
		versions, err := index.ListChartVersions(t.Context(), repositoryURL, chartName)

		// then
		require.NoError(t, err)
		assert.Equal(t, []entities.ChartVersion{{Version: "1.2.0"}, {Version: "1.3.0"}}, versions)
		assert.Equal(t, int32(0), authorizations.Load())
	})
}
