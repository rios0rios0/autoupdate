package helmchart

import (
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/ociregistry"
)

// WithIndexLimit makes r refuse any index larger than limit bytes (for testing).
func WithIndexLimit(r *IndexRepository, limit int64) *IndexRepository {
	r.maxBytes = limit
	return r
}

// AnonymousCredentials returns the credential store chart registries are asked with.
func AnonymousCredentials() ociregistry.CredentialStore {
	return anonymousCredentials{}
}
