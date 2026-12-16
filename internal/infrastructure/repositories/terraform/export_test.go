package terraform

import (
	"context"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// --- Exported types ---

// DepKind is exported for testing.
type DepKind = depKind

// DepWithContent is exported for testing.
type DepWithContent = depWithContent

// UpgradeTask is exported for testing.
type UpgradeTask = upgradeTask

// --- Exported constants ---

const (
	DepKindModule = depKindModule
	DepKindImage  = depKindImage
	DepKindChart  = depKindChart
)

// --- Exported constructors ---

// NewUpgradeTask creates an upgradeTask for testing.
func NewUpgradeTask(dep entities.Dependency, newVersion, fileContent string, kind depKind) UpgradeTask {
	return upgradeTask{
		dep:         dep,
		newVersion:  newVersion,
		fileContent: fileContent,
		kind:        kind,
		chart:       nil,
	}
}

// NewDepWithContent creates a depWithContent for testing.
func NewDepWithContent(dep entities.Dependency, content string, kind depKind) DepWithContent {
	return depWithContent{
		Dependency:  dep,
		FileContent: content,
		Kind:        kind,
		Chart:       nil,
		Hold:        holdNone,
	}
}

// --- Exported function wrappers ---

// IsSemverLike is exported for testing.
func IsSemverLike(version string) bool {
	return isSemverLike(version)
}

// IsGitModule is exported for testing.
func IsGitModule(source string) bool {
	return isGitModule(source)
}

// ExtractVersion is exported for testing.
func ExtractVersion(source string) string {
	return extractVersion(source)
}

// RemoveVersionFromSource is exported for testing.
func RemoveVersionFromSource(source string) string {
	return removeVersionFromSource(source)
}

// ExtractRepoName is exported for testing.
func ExtractRepoName(source string) string {
	return extractRepoName(source)
}

// IsNewerVersion is exported for testing.
func IsNewerVersion(current, newVersion string, allowMajorUpdates bool) bool {
	return isNewerVersion(current, newVersion, allowMajorUpdates)
}

// NormalizeVersion is exported for testing.
func NormalizeVersion(version string) string {
	return normalizeVersion(version)
}

// ApplyVersionUpgrade is exported for testing.
func ApplyVersionUpgrade(content string, dep entities.Dependency, newVersion string) string {
	return applyVersionUpgrade(content, dep, newVersion)
}

// ApplyImageVersionUpgrade is exported for testing.
func ApplyImageVersionUpgrade(content string, dep entities.Dependency, newVersion string) string {
	return applyImageVersionUpgrade(content, dep, newVersion)
}

// BuildSourceWithVersion is exported for testing.
func BuildSourceWithVersion(source, version string) string {
	return buildSourceWithVersion(source, version)
}

// ScanTerraformFile is exported for testing.
func ScanTerraformFile(content, filePath string) []entities.Dependency {
	return scanTerraformFile(content, filePath)
}

// ScanWithRegex is exported for testing.
func ScanWithRegex(content, filePath string) []entities.Dependency {
	return scanWithRegex(content, filePath)
}

// ScanHCLFile is exported for testing.
func ScanHCLFile(content, filePath string) []entities.Dependency {
	scanned := scanHCLFile(content, filePath)
	deps := make([]entities.Dependency, 0, len(scanned))
	for _, dc := range scanned {
		deps = append(deps, dc.Dependency)
	}
	return deps
}

// ScanAllDependencies is exported for testing: the scan through the provider's API.
func ScanAllDependencies(
	ctx context.Context,
	u *UpdaterRepository,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) []DepWithContent {
	return u.scanAllDependencies(ctx, provider, repo)
}

// CountByKind is exported for testing.
func CountByKind(tasks []upgradeTask) (int, int) {
	return countByKind(tasks)
}

// GenerateBranchName is exported for testing.
func GenerateBranchName(tasks []upgradeTask) string {
	return generateBranchName(tasks)
}

// GenerateCommitMessage is exported for testing.
func GenerateCommitMessage(tasks []upgradeTask) string {
	return generateCommitMessage(tasks)
}

// GeneratePRTitle is exported for testing.
func GeneratePRTitle(tasks []upgradeTask) string {
	return generatePRTitle(tasks)
}

// GeneratePRDescription is exported for testing.
func GeneratePRDescription(tasks []upgradeTask) string {
	return generatePRDescription(tasks, nil, nil)
}

// ApplyUpgrades is exported for testing.
func ApplyUpgrades(tasks []upgradeTask) []entities.FileChange {
	return applyUpgrades(tasks, nil, nil)
}

// AppendChangelogEntry is exported for testing.
func AppendChangelogEntry(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	upgrades []upgradeTask,
	fileChanges []entities.FileChange,
) []entities.FileChange {
	return appendChangelogEntry(ctx, provider, repo, upgrades, fileChanges)
}

// StripVersionPrefix is exported for testing.
func StripVersionPrefix(v string) string {
	return stripVersionPrefix(v)
}

// ExtractChangelogVersions is exported for testing.
func ExtractChangelogVersions(content string) map[string]bool {
	return extractChangelogVersions(content)
}

// FindLatestChangelogVersion is exported for testing.
func FindLatestChangelogVersion(
	ctx context.Context,
	provider repositories.ProviderRepository,
	depRepo *entities.Repository,
	tags []string,
) string {
	return findLatestChangelogVersion(ctx, provider, depRepo, tags)
}

// UpgradeTaskNewVersion returns the newVersion field from an upgradeTask.
func UpgradeTaskNewVersion(t UpgradeTask) string {
	return t.newVersion
}

// LocalScanAllDependencies is exported for testing.
func LocalScanAllDependencies(u *UpdaterRepository, repoDir string) []DepWithContent {
	return u.localScanAllDependencies(repoDir, entities.PathScope{})
}

// DetermineUpgrades is exported for testing.
func DetermineUpgrades(
	ctx context.Context,
	u *UpdaterRepository,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	allDeps []DepWithContent,
	allowMajorUpdates bool,
) []UpgradeTask {
	//nolint:exhaustruct // only the major setting matters to these callers
	opts := entities.UpdateOptions{AllowMajorUpdates: allowMajorUpdates}
	return u.planUpgrades(ctx, provider, repo, allDeps, opts).upgrades
}

// CreateUpgradePR is exported for testing.
func CreateUpgradePR(
	ctx context.Context,
	u *UpdaterRepository,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
	upgrades []UpgradeTask,
) ([]entities.PullRequest, error) {
	return u.createUpgradePR(
		ctx,
		provider,
		repo,
		opts,
		upgradePlan{upgrades: upgrades, held: nil, heldCharts: nil},
		nil,
	)
}

// ResolveTagsForSource is exported for testing.
func ResolveTagsForSource(
	ctx context.Context,
	provider repositories.ProviderRepository,
	currentRepo entities.Repository,
	source string,
) ([]string, *entities.Repository) {
	return resolveTagsForSource(ctx, provider, currentRepo, source)
}

// DependencyChanges is exported for testing.
func DependencyChanges(upgrades []upgradeTask) []entities.DependencyChange {
	return dependencyChanges(upgrades)
}

// HeldUpgrade is exported for testing.
type HeldUpgrade = heldUpgrade

// NewUpdaterRepositoryForTest creates an updater that asks registries through registry.
func NewUpdaterRepositoryForTest(registry repositories.ImageRegistryRepository) *UpdaterRepository {
	return &UpdaterRepository{registry: registry, charts: nil}
}

// NewUpdaterRepositoryWithChartsForTest creates an updater that asks chart repositories
// through charts.
func NewUpdaterRepositoryWithChartsForTest(charts repositories.ChartIndexRepository) *UpdaterRepository {
	return &UpdaterRepository{registry: nil, charts: charts}
}

// PlanUpgrades is exported for testing.
func PlanUpgrades(
	ctx context.Context,
	u *UpdaterRepository,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	allDeps []DepWithContent,
	opts entities.UpdateOptions,
) ([]UpgradeTask, []HeldUpgrade) {
	plan := u.planUpgrades(ctx, provider, repo, allDeps, opts)
	return plan.upgrades, plan.held
}

// HeldCandidate returns the tag a held upgrade left out.
func HeldCandidate(h HeldUpgrade) string {
	return h.candidate
}

// HeldDescription returns why a held upgrade was left out.
func HeldDescription(h HeldUpgrade) string {
	return h.describe()
}

// ImageCandidates is exported for testing.
func ImageCandidates(current string, tags []string) []string {
	return imageCandidates(current, tags)
}

// GeneratePRDescriptionWithHeld is exported for testing.
func GeneratePRDescriptionWithHeld(tasks []upgradeTask, held []heldUpgrade) string {
	return generatePRDescription(tasks, held, nil)
}

// UpgradeTaskImage returns the image or module source an upgradeTask moves.
func UpgradeTaskImage(t UpgradeTask) string {
	return t.dep.Source
}

// NewChartUpgradeTask creates an upgradeTask moving the chart a dependency names, from and to
// the given application versions, for testing.
func NewChartUpgradeTask(dep entities.Dependency, newVersion, fromAppVersion, toAppVersion string) UpgradeTask {
	pin := &chartPin{
		repository: dep.Source,
		chart:      dep.Name,
		variable:   "",
		module:     "",
		input:      "",
		offset:     0,
		hold:       holdNone,
		blocked:    "",
		releases:   nil,
	}
	return upgradeTask{
		dep:         dep,
		newVersion:  newVersion,
		fileContent: "",
		kind:        depKindChart,
		chart:       &chartUpgrade{pin: pin, fromAppVersion: fromAppVersion, toAppVersion: toAppVersion},
	}
}

// ChooseChartVersion is exported for testing. It returns the version a pin moves to and the
// newest version, each "" when there is none.
func ChooseChartVersion(current string, versions []entities.ChartVersion, allowMajor bool) (string, string) {
	choice := chooseChartVersion(current, versions, allowMajor)
	chosen, newest := "", ""
	if choice.chosen != nil {
		chosen = choice.chosen.Version
	}
	if choice.newest != nil {
		newest = choice.newest.Version
	}
	return chosen, newest
}

// ChangelogEntries is exported for testing.
func ChangelogEntries(upgrades []upgradeTask) []string {
	return changelogEntries(upgrades)
}

// DepKindRegistryImage is exported for testing.
const DepKindRegistryImage = depKindRegistryImage

// NewUpdaterRepositoryWithImagesForTest creates an updater that asks the registries image
// references name through images.
func NewUpdaterRepositoryWithImagesForTest(images repositories.ImageManifestRepository) *UpdaterRepository {
	return &UpdaterRepository{registry: nil, charts: nil, images: images}
}

// RegistryImageLiteral returns the literal an image pinned by its full reference is written as.
func RegistryImageLiteral(dc DepWithContent) string {
	if dc.Image == nil {
		return ""
	}
	return dc.Image.written()
}

// ApplyRegistryImageUpgrade is exported for testing.
func ApplyRegistryImageUpgrade(content string, task UpgradeTask) string {
	return applyRegistryImageUpgrade(content, task)
}
