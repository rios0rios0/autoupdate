// Package helmchart reads which versions of a Helm chart a chart repository publishes: the
// `index.yaml` of an HTTPS repository, or the tags of the chart's repository in an OCI
// registry.
package helmchart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/ociregistry"
)

const (
	// requestTimeout bounds every request, an index download included.
	requestTimeout = 60 * time.Second

	// bytesPerMiB is one mebibyte.
	bytesPerMiB = 1 << 20

	// maxIndexBytes bounds how much of one index is read. A large public repository's index
	// is several megabytes and the largest measured 28 MB; a document larger than this is
	// refused rather than parsed.
	maxIndexBytes = 64 * bytesPerMiB

	// maxRedirects is how many redirects one index request follows.
	maxRedirects = 10

	// clientName identifies this program to chart repositories.
	clientName = "autoupdate"

	// indexFileName is the file every HTTPS chart repository serves at its root.
	indexFileName = "index.yaml"

	schemeHTTPS = "https"
	schemeOCI   = "oci"
)

var (
	// ErrUnsupportedRepository is returned for a repository that is neither an `https://`
	// nor an `oci://` URL.
	ErrUnsupportedRepository = errors.New("not an https:// or oci:// chart repository")

	// ErrUnreadableIndex is returned when a chart repository cannot be read: unreachable,
	// refusing the request, or answering something that is not an index.
	ErrUnreadableIndex = errors.New("the chart repository could not be read")
)

// IndexRepository implements repositories.ChartIndexRepository.
//
// Every repository is read once per run, however many charts, files and repositories being
// updated ask for it: one index lists every chart its repository publishes, and an index can
// be several megabytes. The answer is kept for the life of the instance, which is one run,
// and so is a failure, so an unreachable repository is not asked again either.
//
// Nothing is sent with a request but the request: the repository is named by the repository
// being updated, so no credential the operator holds may reach it.
type IndexRepository struct {
	client   *http.Client
	registry repositories.ImageRegistryRepository
	cache    *indexCache
	// maxBytes is the largest index read.
	maxBytes int64
}

var _ repositories.ChartIndexRepository = (*IndexRepository)(nil)

// NewIndexRepository returns a reader that downloads HTTPS indexes and lists OCI tags
// anonymously.
func NewIndexRepository() *IndexRepository {
	client := &http.Client{Timeout: requestTimeout, CheckRedirect: followSecureRedirect}
	return NewIndexRepositoryWithDeps(client, ociregistry.NewRegistryRepositoryWithDeps(client, anonymousCredentials{}))
}

// NewIndexRepositoryWithDeps returns a reader that downloads indexes through client and lists
// OCI tags through registry. The client is copied, so the redirect rule is this reader's own
// whatever the client was built with.
func NewIndexRepositoryWithDeps(client *http.Client, registry repositories.ImageRegistryRepository) *IndexRepository {
	guarded := *client
	guarded.CheckRedirect = followSecureRedirect
	return &IndexRepository{client: &guarded, registry: registry, cache: newIndexCache(), maxBytes: maxIndexBytes}
}

// ListChartVersions implements repositories.ChartIndexRepository.
func (r *IndexRepository) ListChartVersions(
	ctx context.Context, repositoryURL, chart string,
) ([]entities.ChartVersion, error) {
	location, err := url.Parse(repositoryURL)
	if err != nil || location.Host == "" {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedRepository, redact(repositoryURL))
	}

	switch strings.ToLower(location.Scheme) {
	case schemeHTTPS:
		return r.indexVersions(ctx, location, chart)
	case schemeOCI:
		return r.ociVersions(ctx, location, chart)
	}
	return nil, fmt.Errorf("%w: %q", ErrUnsupportedRepository, location.Redacted())
}

// indexVersions reads chart's versions from the index an HTTPS repository serves.
func (r *IndexRepository) indexVersions(
	ctx context.Context, location *url.URL, chart string,
) ([]entities.ChartVersion, error) {
	indexURL := location.JoinPath(indexFileName)
	charts, err := r.cache.load(ctx, indexURL.String(), func(readCtx context.Context) (chartIndex, error) {
		return r.fetchIndex(readCtx, indexURL)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(charts[chart]), nil
}

// ociVersions reads chart's versions from the tags of its repository in an OCI registry.
//
// Helm pushes a chart version as a tag, writing the `+` of build metadata as `_`, which a
// tag cannot hold; the tags are read back the same way. A tag carries no application
// version, so none is reported.
func (r *IndexRepository) ociVersions(
	ctx context.Context, location *url.URL, chart string,
) ([]entities.ChartVersion, error) {
	host, repository := ociReference(location, chart)
	charts, err := r.cache.load(
		ctx,
		schemeOCI+"://"+host+"/"+repository,
		func(readCtx context.Context) (chartIndex, error) {
			tags, listErr := r.registry.ListTags(readCtx, host, repository)
			if listErr != nil {
				return nil, fmt.Errorf("%w: %w", ErrUnreadableIndex, listErr)
			}

			versions := make([]entities.ChartVersion, 0, len(tags))
			for _, tag := range tags {
				versions = append(versions, entities.ChartVersion{Version: strings.ReplaceAll(tag, "_", "+")})
			}
			return chartIndex{chart: versions}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	return slices.Clone(charts[chart]), nil
}

// fetchIndex downloads and reads one index.
func (r *IndexRepository) fetchIndex(ctx context.Context, indexURL *url.URL) (chartIndex, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build the request for %s: %w", indexURL.Redacted(), err)
	}
	req.Header.Set("User-Agent", clientName)

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableIndex, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s answered %d", ErrUnreadableIndex, indexURL.Redacted(), resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, r.maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: failed to read %s: %w", ErrUnreadableIndex, indexURL.Redacted(), err)
	}
	if int64(len(body)) > r.maxBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrUnreadableIndex, indexURL.Redacted(), r.maxBytes)
	}

	return parseIndex(body, indexURL)
}

// indexDocument is the part of a chart repository index this reader needs: each chart's
// versions and the application version each one deploys. A release's `created` date is
// deliberately not read: one repository can publish several release lines on the same day,
// and an older line can be released after a newer one, so the order of versions is decided
// by their own precedence and nothing else.
type indexDocument struct {
	APIVersion string                  `yaml:"apiVersion"`
	Entries    map[string][]indexEntry `yaml:"entries"`
}

// indexEntry is one chart release of an index.
type indexEntry struct {
	Version    string `yaml:"version"`
	AppVersion string `yaml:"appVersion"`
}

// parseIndex reads an index document. Like Helm, it takes a document without an
// `apiVersion` for something other than an index -- an error page served with a 200 -- rather
// than for a repository that publishes nothing.
func parseIndex(body []byte, indexURL *url.URL) (chartIndex, error) {
	var document indexDocument
	if err := yaml.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf(
			"%w: %s is not a chart repository index: %w",
			ErrUnreadableIndex,
			indexURL.Redacted(),
			err,
		)
	}
	if document.APIVersion == "" {
		return nil, fmt.Errorf("%w: %s is not a chart repository index: it names no apiVersion",
			ErrUnreadableIndex, indexURL.Redacted())
	}

	charts := make(chartIndex, len(document.Entries))
	for name, entries := range document.Entries {
		versions := make([]entities.ChartVersion, 0, len(entries))
		for _, entry := range entries {
			if entry.Version == "" {
				continue
			}
			versions = append(versions, entities.ChartVersion{Version: entry.Version, AppVersion: entry.AppVersion})
		}
		charts[name] = versions
	}
	return charts, nil
}

// ociReference splits an `oci://` repository and a chart name into the registry's host and
// the repository whose tags are the chart's versions: `oci://registry.example.com/charts`
// and `example-chart` are `registry.example.com` and `charts/example-chart`.
func ociReference(location *url.URL, chart string) (string, string) {
	base := strings.Trim(location.Path, "/")
	if base == "" {
		return location.Host, chart
	}
	return location.Host, base + "/" + chart
}

// followSecureRedirect follows a redirect only to another HTTPS address, on any host: a
// chart repository published through a static site is often served from somewhere else than
// the address it is known by, but a downgrade to plain HTTP would let anyone on the way
// answer with an index of their own.
func followSecureRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: stopped after %d redirects", ErrUnreadableIndex, maxRedirects)
	}
	if !strings.EqualFold(req.URL.Scheme, schemeHTTPS) {
		return fmt.Errorf("%w: redirected to %s, which is not HTTPS", ErrUnreadableIndex, req.URL.Redacted())
	}
	return nil
}

// redact hides the password of a URL that could be parsed, for an error message.
func redact(raw string) string {
	location, err := url.Parse(raw)
	if err != nil {
		return "the repository URL"
	}
	return location.Redacted()
}

// anonymousCredentials holds no credential for any registry. A chart repository is named by
// the repository being updated, not by the operator, so its registry is only ever asked
// anonymously: the operator's registry credentials must never be sent to a host a
// repository chose, which is also why image_registries is the operator's alone.
type anonymousCredentials struct{}

// Lookup implements ociregistry.CredentialStore.
func (anonymousCredentials) Lookup(context.Context, string) (ociregistry.Credential, error) {
	return ociregistry.Credential{}, nil
}
