package javascript

import (
	"context"
	"strings"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/cmdrunner"
)

// HasOnlyLockfileVersionChanges is exported for testing.
func HasOnlyLockfileVersionChanges(ctx context.Context, repoDir string) bool {
	return hasOnlyLockfileVersionChanges(ctx, repoDir)
}

// IsPackageLockOnlyVersionSync is exported for testing.
func IsPackageLockOnlyVersionSync(ctx context.Context, repoDir string) bool {
	return isPackageLockOnlyVersionSync(ctx, repoDir)
}

// RevertWorkingTreeChanges is exported for testing.
func RevertWorkingTreeChanges(ctx context.Context, repoDir string) {
	revertWorkingTreeChanges(ctx, repoDir)
}

// ParseNodeVersionFile is exported for testing.
func ParseNodeVersionFile(content string) string {
	return parseNodeVersionFile(content)
}

// IsLTSRelease is exported for testing.
func IsLTSRelease(release nodeRelease) bool {
	return isLTSRelease(release)
}

// DetectPackageManager is exported for testing (remote-mode detection).
func DetectPackageManager(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) string {
	return detectPackageManager(ctx, provider, repo)
}

// NodeRelease is exported for testing.
type NodeRelease = nodeRelease

// VersionContext is exported for testing.
type VersionContext = versionContext

// UpgradeParams is exported for testing.
type UpgradeParams = upgradeParams

// NewUpdaterRepositoryForTest creates an updater with an injected version fetcher.
func NewUpdaterRepositoryForTest(vf VersionFetcher) *UpdaterRepository {
	return &UpdaterRepository{versionFetcher: vf}
}

// ResolveVersionContext is exported for testing.
func ResolveVersionContext(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	latestVersion string,
) *versionContext {
	return resolveVersionContext(ctx, provider, repo, latestVersion)
}

// ReadCurrentNodeVersion is exported for testing.
func ReadCurrentNodeVersion(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) string {
	return readCurrentNodeVersion(ctx, provider, repo)
}

// BuildUpgradeScript is exported for testing.
func BuildUpgradeScript(params upgradeParams, repoDir string) string {
	return buildUpgradeScript(params, repoDir)
}

// WriteGitAuth is exported for testing.
func WriteGitAuth(params upgradeParams) string {
	var sb strings.Builder
	writeGitAuth(&sb, params)
	return sb.String()
}

// WriteJSUpgradeCommands is exported for testing.
func WriteJSUpgradeCommands(params upgradeParams) string {
	var sb strings.Builder
	writeJSUpgradeCommands(&sb, params)
	return sb.String()
}

// WriteDockerfileUpdate is exported for testing.
func WriteDockerfileUpdate() string {
	var sb strings.Builder
	writeDockerfileUpdate(&sb)
	return sb.String()
}

// WriteCommitAndPush is exported for testing.
func WriteCommitAndPush() string {
	var sb strings.Builder
	writeCommitAndPush(&sb)
	return sb.String()
}

// BuildEnv is exported for testing.
func BuildEnv(params upgradeParams, repoDir string) []string {
	return buildEnv(params, repoDir)
}

// BuildBatchJSScript is exported for testing.
func BuildBatchJSScript(allowMajorUpdates bool) string {
	return buildBatchJSScript(allowMajorUpdates)
}

// LocalUpgradeParamsExported is exported for testing.
type LocalUpgradeParamsExported = localUpgradeParams

// BuildLocalUpgradeScript is exported for testing.
func BuildLocalUpgradeScript(params localUpgradeParams) string {
	return buildLocalUpgradeScript(params)
}

// WriteLocalAuth is exported for testing.
func WriteLocalAuth(params localUpgradeParams) string {
	var sb strings.Builder
	writeLocalAuth(&sb, params)
	return sb.String()
}

// BuildLocalEnv is exported for testing.
func BuildLocalEnv(params localUpgradeParams) []string {
	return buildLocalEnv(params)
}

// DetectLocalPackageManager is exported for testing.
func DetectLocalPackageManager(repoDir string) string {
	return detectLocalPackageManager(repoDir)
}

// ReadLocalNodeVersion is exported for testing.
func ReadLocalNodeVersion(repoDir string) string {
	return readLocalNodeVersion(repoDir)
}

// NewUpdaterRepositoryWithDepsExported creates a JavaScript updater with injected dependencies (for testing).
func NewUpdaterRepositoryWithDepsExported(vf VersionFetcher, runner ...cmdrunner.Runner) *UpdaterRepository {
	u := &UpdaterRepository{versionFetcher: vf, cmdRunner: cmdrunner.NewDefaultRunner()}
	if len(runner) > 0 {
		u.cmdRunner = runner[0]
	}
	return u
}

// HandleDryRunLocal is exported for testing.
func HandleDryRunLocal(vCtx *versionContext, repoDir, pkgMgr string) *LocalResult {
	return handleDryRunLocal(vCtx, repoDir, pkgMgr)
}

// SetLocalCmdRunner overrides the package-level local command runner for testing.
func SetLocalCmdRunner(r cmdrunner.Runner) func() {
	old := localCmdRunner
	localCmdRunner = r
	return func() { localCmdRunner = old }
}

// RunLanguageUpgradeScript is exported for testing the local upgrade script execution.
func RunLanguageUpgradeScript(
	ctx context.Context,
	repoDir string,
	vCtx *versionContext,
	pkgMgr string,
	opts LocalUpgradeOptions,
) (string, error) {
	return runLanguageUpgradeScript(ctx, repoDir, vCtx, pkgMgr, opts)
}

// ExecuteLocalUpgrade is exported for testing the local upgrade without the network the
// latest Node.js version is read from.
func ExecuteLocalUpgrade(
	ctx context.Context,
	repoDir string,
	vCtx *versionContext,
	pkgMgr string,
	opts LocalUpgradeOptions,
) (*LocalResult, error) {
	return executeLocalUpgrade(ctx, repoDir, vCtx, pkgMgr, opts)
}

// ChangelogEntries is exported for testing.
func ChangelogEntries(vCtx *versionContext) []string {
	return changelogEntries(vCtx)
}

// DeclaredRanges is exported for testing.
func DeclaredRanges(content []byte) (map[string]string, error) {
	return declaredRanges(content)
}

// ResolveLockfile is exported for testing; name is the lockfile's file name.
func ResolveLockfile(name string, lock []byte, dir string, declared map[string]string) (map[string]string, error) {
	return lockfileResolvers[name](lock, dir, declared)
}

// ObservePackageChanges is exported for testing.
func ObservePackageChanges(ctx context.Context, repoDir string) ([]entities.DependencyChange, error) {
	return observePackageChanges(ctx, repoDir)
}

// LeftOutDependencies is exported for testing.
func LeftOutDependencies(output string) []string {
	return leftOutDependencies(output)
}
