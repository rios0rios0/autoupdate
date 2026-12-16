package repositorydoubles

import (
	"context"
	"errors"
	"sync"

	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// StubImageRegistryRepository implements repositories.ImageManifestRepository with canned
// answers keyed by "<registry>/<repository>" (tags) and "<registry>/<repository>:<reference>"
// (digests), and records every lookup it is asked for.
type StubImageRegistryRepository struct {
	mu sync.Mutex

	// Tags is what each registry holds for each repository. A key it does not list answers
	// an empty list, as a registry with no such repository does.
	Tags map[string][]string
	// Errs makes the lookup of a key fail.
	Errs map[string]error
	// Lookups records every "<registry>/<repository>" asked for, in order.
	Lookups []string

	// Digests is the manifest digest each "<registry>/<repository>:<reference>" resolves to.
	// A key it does not list fails, as a registry holding no such manifest does.
	Digests map[string]string
	// DigestErrs makes the digest lookup of a key fail.
	DigestErrs map[string]error
	// DigestLookups records every "<registry>/<repository>:<reference>" asked for, in order.
	DigestLookups []string
}

// errNoManifest is what the stub answers for a digest it was given no answer for.
var errNoManifest = errors.New("no manifest")

var _ repositories.ImageManifestRepository = (*StubImageRegistryRepository)(nil)

// ListTags returns the canned answer for registry and repository.
func (s *StubImageRegistryRepository) ListTags(_ context.Context, registry, repository string) ([]string, error) {
	key := registry + "/" + repository

	s.mu.Lock()
	s.Lookups = append(s.Lookups, key)
	s.mu.Unlock()

	if err, ok := s.Errs[key]; ok {
		return nil, err
	}
	return s.Tags[key], nil
}

// ManifestDigest returns the canned digest for registry, repository and reference.
func (s *StubImageRegistryRepository) ManifestDigest(
	_ context.Context, registry, repository, reference string,
) (string, error) {
	key := registry + "/" + repository + ":" + reference

	s.mu.Lock()
	s.DigestLookups = append(s.DigestLookups, key)
	s.mu.Unlock()

	if err, ok := s.DigestErrs[key]; ok {
		return "", err
	}
	digest, ok := s.Digests[key]
	if !ok {
		return "", errNoManifest
	}
	return digest, nil
}
