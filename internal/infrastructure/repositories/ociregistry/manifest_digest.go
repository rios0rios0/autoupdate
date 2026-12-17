package ociregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	// dockerHubReference is how an image reference names Docker Hub.
	dockerHubReference = "docker.io"
	// dockerHubAPIHost is the host Docker Hub's registry API answers on.
	dockerHubAPIHost = "registry-1.docker.io"

	// digestHeader carries the digest of the manifest a registry serves.
	digestHeader = "Docker-Content-Digest"

	// maxManifestBytes bounds how much of a manifest is read when the registry does not name
	// its digest and the digest has to be computed from the bytes.
	maxManifestBytes = 4 << 20
)

// manifestAccept is what a manifest request accepts, the multi-platform kinds first: a
// registry holding an index for the tag serves the index, whose digest is the one a pin of a
// multi-architecture image must carry, and a registry holding a single manifest serves that.
// It is never a platform's manifest picked out of an index, which would pin one architecture.
//
//nolint:gochecknoglobals // read-only list of media types
var manifestAccept = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

// digestPattern is a manifest digest this program writes: SHA-256, in lowercase hex.
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ErrManifestNotFound is returned when the registry holds no manifest for the reference.
var ErrManifestNotFound = errors.New("the registry holds no manifest for the reference")

// ManifestDigest implements repositories.ImageManifestRepository: the digest registry serves
// for repository at reference, a tag. A tag of a multi-architecture image answers the digest
// of its index.
//
// The digest is asked for with a HEAD, which registries answer with `Docker-Content-Digest`
// and which Docker Hub does not count against its pull limit. A registry that answers the HEAD
// without the header is asked with a GET, and the digest is then the one it names or, failing
// that, the SHA-256 of the manifest it served. Any digest that is not SHA-256 is an error: a
// pin is never written with a digest this program cannot vouch for.
func (r *RegistryRepository) ManifestDigest(
	ctx context.Context, registry, repository, reference string,
) (string, error) {
	if err := checkRepository(repository); err != nil {
		return "", err
	}
	if err := checkTag(reference); err != nil {
		return "", err
	}
	host := APIHost(registry)
	base := &url.URL{Scheme: httpsScheme, Host: host, Path: "/"}
	// #nosec G125 -- checkRepository and checkTag let through only a repository name and a
	// tag the OCI Distribution specification allows: the name's slashes are the path's own,
	// which url.PathEscape would turn into %2F.
	target := base.JoinPath("v2", repository, "manifests", reference)
	session := &registrySession{repository: r, host: host, scope: "repository:" + repository + ":pull"}

	digest, err := session.manifestDigest(ctx, http.MethodHead, target)
	if err != nil {
		return "", err
	}
	if digest == "" {
		if digest, err = session.manifestDigest(ctx, http.MethodGet, target); err != nil {
			return "", err
		}
	}

	if !digestPattern.MatchString(digest) {
		return "", fmt.Errorf("%w: %s named the digest %q, which is not a SHA-256 digest",
			ErrUnexpectedResponse, host, digest)
	}
	return digest, nil
}

// manifestDigest sends one manifest request, authenticating once when the registry asks, and
// reads the digest of what it serves: the header, or for a GET without one, the body's hash.
func (s *registrySession) manifestDigest(ctx context.Context, method string, target *url.URL) (string, error) {
	resp, err := s.send(ctx, method, target, manifestAccept)
	if err != nil {
		return "", err
	}

	if resp.StatusCode == http.StatusUnauthorized && !s.authenticated {
		asked := parseChallenge(resp.Header.Get("WWW-Authenticate"))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()

		if authErr := s.authenticate(ctx, asked); authErr != nil {
			return "", authErr
		}
		if resp, err = s.send(ctx, method, target, manifestAccept); err != nil {
			return "", err
		}
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", fmt.Errorf("%w: %s answered 404 for %s", ErrManifestNotFound, target.Host, target.Path)
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", fmt.Errorf("%w: %s answered %d", ErrUnauthorized, target.Host, resp.StatusCode)
	default:
		return "", fmt.Errorf("%w: %s answered %d", ErrUnexpectedResponse, target.Host, resp.StatusCode)
	}

	if digest := strings.TrimSpace(resp.Header.Get(digestHeader)); digest != "" || method == http.MethodHead {
		return digest, nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return "", fmt.Errorf("failed to read the manifest %s served: %w", target.Host, err)
	}
	if len(body) > maxManifestBytes {
		return "", fmt.Errorf("%w: %s served a manifest larger than %d bytes",
			ErrUnexpectedResponse, target.Host, maxManifestBytes)
	}
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
