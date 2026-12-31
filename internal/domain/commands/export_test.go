package commands

import (
	"context"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// ParseRemoteURL exports parseRemoteURL for testing.
var ParseRemoteURL = parseRemoteURL //nolint:gochecknoglobals // test export

// RemoteInfo exports remoteInfo for testing.
type RemoteInfo = remoteInfo

// LocalPRInfoForTest exports localPRInfo for testing.
type LocalPRInfoForTest = localPRInfo

// GeneratePRContent exports generatePRContent for testing.
var GeneratePRContent = generatePRContent //nolint:gochecknoglobals // test export

// FilterRepositories exports filterRepositories for testing.
func FilterRepositories(
	repos []entities.Repository,
	settings *entities.Settings,
) []entities.Repository {
	return filterRepositories(repos, settings)
}

// ResolveLocalSettings exports resolveLocalSettings for testing.
var ResolveLocalSettings = resolveLocalSettings //nolint:gochecknoglobals // test export

// LoadRepoSettings exports loadRepoSettings for testing.
var LoadRepoSettings = loadRepoSettings //nolint:gochecknoglobals // test export

// LocalUpgradeHandlerFor exports localUpgradeHandlerFor for testing.
var LocalUpgradeHandlerFor = localUpgradeHandlerFor //nolint:gochecknoglobals // test export

// LocalUpgradeHandlers exports localUpgradeHandlers for testing.
var LocalUpgradeHandlers = localUpgradeHandlers //nolint:gochecknoglobals // test export

// ServiceTypeToProvider exports serviceTypeToProvider for testing.
var ServiceTypeToProvider = serviceTypeToProvider //nolint:gochecknoglobals // test export

// DetectDefaultBranch exports detectDefaultBranch for testing.
var DetectDefaultBranch = detectDefaultBranch //nolint:gochecknoglobals // test export

// ParseGitRemote exports parseGitRemote for testing.
var ParseGitRemote = parseGitRemote //nolint:gochecknoglobals // test export

// LocalTokens exports localTokens for testing.
type LocalTokens = localTokens

// LocalMigrationProvider exports localMigrationProvider for testing.
var LocalMigrationProvider = localMigrationProvider //nolint:gochecknoglobals // test export

// ResolveLocalTokens exports resolveLocalTokens for testing.
var ResolveLocalTokens = (*LocalCommand).resolveLocalTokens //nolint:gochecknoglobals // test export

// AppliedUpdaterResult exports appliedUpdaterResult for testing.
type AppliedUpdaterResult = appliedUpdaterResult

// NewAppliedUpdaterResult constructs an appliedUpdaterResult fixture for tests.
func NewAppliedUpdaterResult(
	name string, result *repositories.LocalUpdateResult,
) AppliedUpdaterResult {
	return appliedUpdaterResult{name: name, result: result}
}

// ApplicableUpdater exports applicableUpdater for testing.
type ApplicableUpdater = applicableUpdater

// NewApplicableUpdaterForTest constructs an applicableUpdater fixture for tests.
func NewApplicableUpdaterForTest(
	updater repositories.UpdaterRepository, opts entities.UpdateOptions,
) ApplicableUpdater {
	return applicableUpdater{updater: updater, opts: opts}
}

// BuildAggregateBranchName exports buildAggregateBranchName for testing.
var BuildAggregateBranchName = buildAggregateBranchName //nolint:gochecknoglobals // test export

// BuildSeparateBranchName exports buildSeparateBranchName for testing.
var BuildSeparateBranchName = buildSeparateBranchName //nolint:gochecknoglobals // test export

// ReturnToBase exports returnToBase for testing.
var ReturnToBase = returnToBase //nolint:gochecknoglobals // test export

// ErrCloneMoved exports errCloneMoved for testing.
var ErrCloneMoved = errCloneMoved

// FilterStaleAggregateBranches exports filterStaleAggregateBranches for testing.
var FilterStaleAggregateBranches = filterStaleAggregateBranches //nolint:gochecknoglobals // test export

// BuildAggregateCommitMessage exports buildAggregateCommitMessage for testing.
var BuildAggregateCommitMessage = buildAggregateCommitMessage //nolint:gochecknoglobals // test export

// BuildAggregatePRTitle exports buildAggregatePRTitle for testing.
var BuildAggregatePRTitle = buildAggregatePRTitle //nolint:gochecknoglobals // test export

// BuildAggregatePRDescription exports buildAggregatePRDescription for testing.
var BuildAggregatePRDescription = buildAggregatePRDescription //nolint:gochecknoglobals // test export

// AnyAutoComplete exports anyAutoComplete for testing.
var AnyAutoComplete = anyAutoComplete //nolint:gochecknoglobals // test export

// AllDryRun exports allDryRun for testing.
var AllDryRun = allDryRun //nolint:gochecknoglobals // test export

// FirstLine exports firstLine for testing.
var FirstLine = firstLine //nolint:gochecknoglobals // test export

// ResolveAggregateTargetBranch exports resolveAggregateTargetBranch for testing.
var ResolveAggregateTargetBranch = resolveAggregateTargetBranch //nolint:gochecknoglobals // test export

// ResolveConcurrency exports resolveConcurrency for testing.
var ResolveConcurrency = resolveConcurrency //nolint:gochecknoglobals // test export

// DefaultRepoConcurrency exports defaultRepoConcurrency for testing.
const DefaultRepoConcurrency = defaultRepoConcurrency

// CleanupStaleAggregateBranches exports cleanupStaleAggregateBranches for testing.
var CleanupStaleAggregateBranches = cleanupStaleAggregateBranches //nolint:gochecknoglobals // test export

// ApplyLocalUpdater exports applyLocalUpdater for testing.
var ApplyLocalUpdater = applyLocalUpdater //nolint:gochecknoglobals // test export

// LocalUpdatersFor exports localUpdatersFor for testing.
var LocalUpdatersFor = (*LocalCommand).localUpdatersFor //nolint:gochecknoglobals // test export

// UpdaterOf returns the updater an applicable updater wraps.
func UpdaterOf(au ApplicableUpdater) repositories.UpdaterRepository { return au.updater }

// LocalUpgradeHandler exports localUpgradeHandler for testing.
type LocalUpgradeHandler = localUpgradeHandler

// BranchNameOf returns the branch a run asked a dedicated upgrade to use.
func BranchNameOf(opts LocalOptions) string { return opts.branchName }

// NewLocalTokensForTest builds the tokens of a local run: git's, and the API's.
func NewLocalTokensForTest(gitToken, apiToken string) LocalTokens {
	return localTokens{Git: gitToken, api: func(context.Context) (string, error) { return apiToken, nil }}
}

// RunDedicatedUpgrade exports runDedicatedUpgrade for testing.
var RunDedicatedUpgrade = (*LocalCommand).runDedicatedUpgrade //nolint:gochecknoglobals // test export

// UpgradeEveryEcosystemForTest runs upgradeEveryEcosystem with the given dedicated upgrade
// standing in for the primary language's, which no test can run without the network.
func UpgradeEveryEcosystemForTest(
	ctx context.Context,
	cmd *LocalCommand,
	repoDir string,
	remote *RemoteInfo,
	tokens LocalTokens,
	repo entities.Repository,
	opts LocalOptions,
	dedicatedUpdater string,
	handler LocalUpgradeHandler,
	others []ApplicableUpdater,
) error {
	primary := primaryUpgrade{updater: dedicatedUpdater, dedicated: true, handler: handler}
	return cmd.upgradeEveryEcosystem(ctx, repoDir, remote, tokens, repo, opts, primary, others)
}
