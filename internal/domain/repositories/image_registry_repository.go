package repositories

import "context"

// ImageRegistryRepository reads what a container registry holds.
type ImageRegistryRepository interface {
	// ListTags returns every tag registry holds for repository: `team/api`, or `api` for an
	// image kept at the registry's root. A registry with no repository by that name answers
	// an empty list and no error.
	//
	// An error means the registry could not be asked -- unreachable, refusing the
	// credentials, answering something that is not a tag list -- and a caller must never
	// read it as "the tag is not there": that would turn an outage into a decision.
	ListTags(ctx context.Context, registry, repository string) ([]string, error)
}

// ImageManifestRepository reads what a container registry holds, and the manifest a tag
// resolves to.
type ImageManifestRepository interface {
	ImageRegistryRepository

	// ManifestDigest returns the digest (`sha256:<hex>`) registry serves for repository at
	// reference, a tag. For a multi-architecture image it is the digest of the image index,
	// never of one platform's manifest, so a pin carrying it pulls the right image on every
	// architecture.
	//
	// An error means the digest is not known -- the registry could not be asked, holds no
	// such manifest, or named a digest that is not SHA-256 -- and a caller must then leave a
	// digest-pinned reference exactly as it is.
	ManifestDigest(ctx context.Context, registry, repository, reference string) (string, error)
}
