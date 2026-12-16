package dockerfile_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/dockerfile"
)

func TestPlanText(t *testing.T) {
	t.Parallel()

	image := dockerfile.NewUpgradeTaskFull("golang", "golang", "1.25.1", "1.25.4", "Dockerfile")
	toolUpgrade := dockerfile.NewAptUpgrade("tool", "5:1.9.0-1~deb12", "5:1.10.2-1~deb12", "Dockerfile", "the source")
	helperUpgrade := dockerfile.NewAptUpgrade("helper", "0.3.0-1", "0.4.0-1", "Dockerfile", "the source")

	t.Run("should keep the text of a plan that moves base images only", func(t *testing.T) {
		t.Parallel()

		// given
		images := []dockerfile.UpgradeTask{image}

		// when
		text := dockerfile.PlanTextOf(images, nil)

		// then
		assert.Equal(t, dockerfile.GenerateBranchName(images), text.Branch)
		assert.Equal(t, dockerfile.GeneratePRTitle(images), text.Title)
		assert.Equal(t, dockerfile.GeneratePRDescription(images), text.Description)
	})

	t.Run("should name a single apt package with a branch-safe version", func(t *testing.T) {
		t.Parallel()

		// given
		apt := []dockerfile.AptUpgradeResult{toolUpgrade}

		// when
		text := dockerfile.PlanTextOf(nil, apt)

		// then
		assert.Equal(t, "chore/upgrade-tool-5-1.10.2-1-deb12", text.Branch)
		assert.Equal(t, "chore(deps): upgraded apt package `tool` from `5:1.9.0-1~deb12` to `5:1.10.2-1~deb12`",
			text.Commit)
		assert.Equal(t, []string{"- changed the apt package `tool` from `5:1.9.0-1~deb12` to `5:1.10.2-1~deb12`"},
			text.Changelog)
		require.Len(t, text.Changes, 1)
		assert.Equal(t, entities.SubjectAptPackage, text.Changes[0].Subject)
	})

	t.Run("should count base images and apt packages together", func(t *testing.T) {
		t.Parallel()

		// given
		apt := []dockerfile.AptUpgradeResult{toolUpgrade, helperUpgrade}

		// when
		mixed := dockerfile.PlanTextOf([]dockerfile.UpgradeTask{image}, apt)
		aptOnly := dockerfile.PlanTextOf(nil, apt)

		// then
		assert.Equal(t, "chore/upgrade-1-docker-images-and-2-apt-packages", mixed.Branch)
		assert.Equal(t, "chore(deps): updated 1 Docker base image and 2 apt packages", mixed.Title)
		assert.Contains(t, mixed.Description, "| golang | 1.25.1 | 1.25.4 | Dockerfile |")
		assert.Contains(t, mixed.Description, "| helper | 0.3.0-1 | 0.4.0-1 | the source | Dockerfile |")
		assert.Len(t, mixed.Changelog, 3)
		assert.Equal(t, "chore/upgrade-2-apt-packages", aptOnly.Branch)
		assert.Equal(t, "chore(deps): upgraded 2 apt packages", aptOnly.Commit)
	})
}

func TestFetchAptFile(t *testing.T) {
	t.Parallel()

	t.Run("should refuse to read anything but HTTPS", func(t *testing.T) {
		t.Parallel()

		// given
		url := "http://packages.example.com/debian/dists/bookworm/InRelease"

		// when
		body, err := dockerfile.FetchAptFile(context.Background(), url)

		// then
		assert.Nil(t, body)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "HTTPS")
	})
}

// TestFetchAptFileOverHTTPS is sequential because it overrides a
// package-level function variable.
//
//nolint:paralleltest // package-level HTTP client is overridden
func TestFetchAptFileOverHTTPS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/dists/bookworm/InRelease":
			_, _ = writer.Write([]byte("Suite: bookworm\n"))
		case "/dists/broken/InRelease":
			writer.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	defer dockerfile.SetAptHTTPClient(server.Client())()

	t.Run("should read a file the repository serves", func(t *testing.T) {
		// given
		url := server.URL + "/dists/bookworm/InRelease"

		// when
		body, err := dockerfile.FetchAptFile(context.Background(), url)

		// then
		require.NoError(t, err)
		data, readErr := io.ReadAll(body)
		require.NoError(t, readErr)
		require.NoError(t, body.Close())
		assert.Equal(t, "Suite: bookworm\n", string(data))
	})

	t.Run("should tell a missing file from a failing repository", func(t *testing.T) {
		// given
		missing, broken := server.URL+"/dists/trixie/InRelease", server.URL+"/dists/broken/InRelease"

		// when
		_, missingErr := dockerfile.FetchAptFile(context.Background(), missing)
		_, brokenErr := dockerfile.FetchAptFile(context.Background(), broken)

		// then
		require.ErrorIs(t, missingErr, dockerfile.ErrAptNotFound)
		require.Error(t, brokenErr)
		assert.NotErrorIs(t, brokenErr, dockerfile.ErrAptNotFound)
	})
}
