package repositorydoubles

import (
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// SpyPathScopedLocalUpdaterRepository is a SpyLocalUpdaterRepository that declares it
// honours UpdateOptions.PathScope (repositories.PathScoper), as the Terraform, Dockerfile
// and pipeline updaters do. Its ApplyUpdateFn receives the scope in the options and is
// what keeps the writes inside it, the way those updaters filter the files they walk.
type SpyPathScopedLocalUpdaterRepository struct {
	*SpyLocalUpdaterRepository
}

var _ repositories.PathScoper = (*SpyPathScopedLocalUpdaterRepository)(nil)

// HonoursPathScope reports that the spy confines ApplyUpdates to UpdateOptions.PathScope.
func (u *SpyPathScopedLocalUpdaterRepository) HonoursPathScope() bool { return true }
