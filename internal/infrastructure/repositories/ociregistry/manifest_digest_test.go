package ociregistry_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/ociregistry"
)

const (
	manifestPath  = "/v2/team/api/manifests/1.2.3"
	indexDigest   = "sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	indexManifest = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`
)

func TestRegistryRepositoryManifestDigest(t *testing.T) {
	t.Parallel()

	t.Run("should read the digest of the index a HEAD for the tag answers", func(t *testing.T) {
		t.Parallel()

		// given
		var method, accept string
		client, host := newRegistry(t, &credentialStoreStub{}, func(w http.ResponseWriter, r *http.Request) {
			method, accept = r.Method, r.Header.Get("Accept")
			if r.URL.Path != manifestPath {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Docker-Content-Digest", indexDigest)
		})

		// when
		digest, err := client.ManifestDigest(t.Context(), host, "team/api", "1.2.3")

		// then
		require.NoError(t, err)
		assert.Equal(t, indexDigest, digest)
		assert.Equal(t, http.MethodHead, method)
		assert.True(t, strings.HasPrefix(accept, "application/vnd.oci.image.index.v1+json, "+
			"application/vnd.docker.distribution.manifest.list.v2+json"),
			"the multi-platform kinds must be accepted first, got %q", accept)
		assert.Contains(t, accept, "application/vnd.oci.image.manifest.v1+json")
		assert.Contains(t, accept, "application/vnd.docker.distribution.manifest.v2+json")
	})

	t.Run("should answer the registry's bearer challenge anonymously before reading the digest", func(t *testing.T) {
		t.Parallel()

		// given
		store := &credentialStoreStub{}
		client, host := newRegistry(t, store, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == tokenPath {
				_, _ = w.Write([]byte(`{"token":"` + fixtureAccessToken + `"}`))
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+fixtureAccessToken {
				bearerChallenge(w, r)
				return
			}
			w.Header().Set("Docker-Content-Digest", indexDigest)
		})

		// when
		digest, err := client.ManifestDigest(t.Context(), host, "team/api", "1.2.3")

		// then
		require.NoError(t, err)
		assert.Equal(t, indexDigest, digest)
	})

	t.Run("should hash the manifest a GET serves when the registry names no digest", func(t *testing.T) {
		t.Parallel()

		// given
		client, host := newRegistry(t, &credentialStoreStub{}, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(indexManifest))
			}
		})
		sum := sha256.Sum256([]byte(indexManifest))

		// when
		digest, err := client.ManifestDigest(t.Context(), host, "team/api", "1.2.3")

		// then
		require.NoError(t, err)
		assert.Equal(t, "sha256:"+hex.EncodeToString(sum[:]), digest)
	})

	t.Run("should fail when the registry holds no manifest for the tag", func(t *testing.T) {
		t.Parallel()

		// given
		client, host := newRegistry(t, &credentialStoreStub{}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})

		// when
		_, err := client.ManifestDigest(t.Context(), host, "team/api", "1.2.3")

		// then
		require.ErrorIs(t, err, ociregistry.ErrManifestNotFound)
	})

	t.Run("should fail when the registry names a digest that is not SHA-256", func(t *testing.T) {
		t.Parallel()

		// given
		client, host := newRegistry(t, &credentialStoreStub{}, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Docker-Content-Digest", "sha512:abc")
		})

		// when
		_, err := client.ManifestDigest(t.Context(), host, "team/api", "1.2.3")

		// then
		require.ErrorIs(t, err, ociregistry.ErrUnexpectedResponse)
	})

	t.Run("should fail when the registry refuses the request", func(t *testing.T) {
		t.Parallel()

		// given
		client, host := newRegistry(t, &credentialStoreStub{}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		})

		// when
		_, err := client.ManifestDigest(t.Context(), host, "team/api", "1.2.3")

		// then
		require.ErrorIs(t, err, ociregistry.ErrUnauthorized)
	})

	t.Run("should fail without asking the registry when the tag or the repository is not one", func(t *testing.T) {
		t.Parallel()

		// given
		var requests atomic.Int32
		client, host := newRegistry(t, &credentialStoreStub{}, func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.Header().Set("Docker-Content-Digest", indexDigest)
		})
		references := [][2]string{
			{"team/api", "../../admin"},
			{"team/api", "1.2.3/../../x"},
			{"team/api", ".1.2.3"},
			{"team/api", "1.2.3?n=1"},
			{"team/api", strings.Repeat("a", 129)},
			{"team/api", ""},
			{"team/../admin", "1.2.3"},
		}

		for _, reference := range references {
			// when
			_, err := client.ManifestDigest(t.Context(), host, reference[0], reference[1])

			// then
			require.ErrorIs(t, err, ociregistry.ErrInvalidReference, "reference %q", reference)
		}
		assert.Zero(t, requests.Load(), "no request may leave for a reference outside the grammar")
	})
}

func TestAPIHost(t *testing.T) {
	t.Parallel()

	t.Run("should send Docker Hub's names to the host its registry API answers on", func(t *testing.T) {
		t.Parallel()

		// given
		names := []string{"docker.io", "index.docker.io", "Docker.io"}

		for _, name := range names {
			// when
			host := ociregistry.APIHost(name)

			// then
			assert.Equal(t, "registry-1.docker.io", host, name)
		}
	})

	t.Run("should leave every other registry on its own name", func(t *testing.T) {
		t.Parallel()

		// given
		name := "quay.io"

		// when
		host := ociregistry.APIHost(name)

		// then
		assert.Equal(t, "quay.io", host)
	})
}
