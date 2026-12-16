package terraform

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	logger "github.com/sirupsen/logrus"
	"github.com/zclconf/go-cty/cty"
	"golang.org/x/mod/semver"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/helmchart"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/ociregistry"
	"github.com/rios0rios0/autoupdate/internal/support"
	langTerraform "github.com/rios0rios0/langforge/pkg/infrastructure/languages/terraform"
)

const (
	updaterName         = "terraform"
	minMatchLen         = 6
	maxDetailedUpgrades = 5
	branchBatchFmt      = "chore/upgrade-%d-dependencies"
	branchSingleFmt     = "chore/upgrade-%s-%s"

	// terraformBlockModule is the HCL block type used to declare a Terraform
	// module. Extracted as a constant to avoid repeated string literals (goconst).
	terraformBlockModule = "module"
)

// depKind distinguishes Terraform module references (in .tf files), container
// image references (in .hcl / Terragrunt files) and the chart versions
// helm_release resources pin (in .tf files).
//
// An image comes in two kinds: one an .hcl file pins by its bare name, an image of the
// organization versioned by the tags of the repository that builds it, and one a .tf or .hcl
// file pins by its full reference, versioned by the registry that serves it.
type depKind int

const (
	depKindModule depKind = iota
	depKindImage
	depKindChart
	depKindRegistryImage
)

// kindDescription is how a kind of dependency is named in a pull request and a changelog.
type kindDescription struct {
	// label is the kind in the pull request's summary table.
	label string
	// subject is the kind in a changelog statement.
	subject entities.DependencySubject
}

// kindDescriptions names every kind of dependency the updater moves.
//
//nolint:gochecknoglobals // read-only lookup table
var kindDescriptions = map[depKind]kindDescription{
	depKindModule:        {label: terraformBlockModule, subject: entities.SubjectTerraformModule},
	depKindImage:         {label: "image", subject: entities.SubjectContainerImage},
	depKindChart:         {label: "chart", subject: entities.SubjectHelmChart},
	depKindRegistryImage: {label: "image", subject: entities.SubjectContainerImage},
}

// UpdaterRepository implements repositories.UpdaterRepository for Terraform module dependencies.
// It reads files via the provider API, detects version refs, and creates PRs
// with updated version strings — no local clone required.
type UpdaterRepository struct {
	// registry is asked which tags a container registry holds, for the image pins of the
	// files an image_registries rule covers. Nil means no registry can be asked, and a pin
	// such a rule covers then stays where it is.
	registry repositories.ImageRegistryRepository

	// charts is asked which versions of a chart its repository publishes, for the chart
	// versions helm_release resources pin. It is kept for the whole run, so a repository is
	// read once however many pins and repositories being updated ask for it. Nil means no
	// chart pin moves.
	charts repositories.ChartIndexRepository

	// images is asked which tags, and which digests, a registry holds for the images a .tf or
	// .hcl file pins by their full reference. It never sends a credential: the repository being
	// updated names the host. Nil means no such pin moves.
	images repositories.ImageManifestRepository
}

var _ repositories.PathScoper = (*UpdaterRepository)(nil)

// NewUpdaterRepository creates a new Terraform updater, which asks the registries an
// image_registries rule names with the credentials the Docker configuration holds, and chart
// repositories and the registries a repository's image references name anonymously.
func NewUpdaterRepository() repositories.UpdaterRepository {
	return &UpdaterRepository{
		registry: ociregistry.NewRegistryRepository(),
		charts:   helmchart.NewIndexRepository(),
		images:   ociregistry.NewAnonymousRegistryRepository(),
	}
}

// NewUpdaterRepositoryWithDeps creates a Terraform updater that asks registries and chart
// repositories through the given clients (for testing).
func NewUpdaterRepositoryWithDeps(
	registry repositories.ImageRegistryRepository,
	charts repositories.ChartIndexRepository,
	images repositories.ImageManifestRepository,
) repositories.UpdaterRepository {
	return &UpdaterRepository{registry: registry, charts: charts, images: images}
}

func (u *UpdaterRepository) Name() string { return updaterName }

// HonoursPathScope reports that ApplyUpdates rewrites only the .tf and .hcl files
// UpdateOptions.PathScope includes.
func (u *UpdaterRepository) HonoursPathScope() bool { return true }

// Detect returns true if the repository contains Terraform marker files (e.g. *.tf, *.hcl).
func (u *UpdaterRepository) Detect(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) bool {
	found, err := support.DetectRemote(ctx, &langTerraform.Detector{}, provider, repo)
	if err != nil {
		logger.Warnf("[terraform] detection error for %s/%s: %v", repo.Organization, repo.Name, err)
		return false
	}
	return found
}

// CreateUpdatePRs scans for outdated Terraform module dependencies,
// groups upgrades by repository, and creates PRs with the changes.
func (u *UpdaterRepository) CreateUpdatePRs(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) ([]entities.PullRequest, error) {
	logger.Infof(
		"[terraform] Scanning %s/%s for Terraform dependencies",
		repo.Organization, repo.Name,
	)

	allDeps := u.scanAllDependencies(ctx, provider, repo)
	if len(allDeps) == 0 {
		return []entities.PullRequest{}, nil
	}

	plan := u.planUpgrades(ctx, provider, repo, allDeps, opts)
	logHeldUpgrades(repo, plan.held)
	logHeldCharts(repo, plan.heldCharts)
	if len(plan.upgrades) == 0 {
		logger.Infof(
			"[terraform] %s/%s: all Terraform dependencies up to date",
			repo.Organization, repo.Name,
		)
		return []entities.PullRequest{}, nil
	}

	logger.Infof(
		"[terraform] %s/%s: found %d dependencies to upgrade",
		repo.Organization, repo.Name, len(plan.upgrades),
	)

	if opts.DryRun {
		for _, up := range plan.upgrades {
			logger.Infof(
				"[terraform] [DRY RUN] Would upgrade %s: %s -> %s",
				dependencyName(up), up.dep.CurrentVer, up.newVersion,
			)
		}
		return []entities.PullRequest{}, nil
	}

	return u.createUpgradePR(ctx, provider, repo, opts, plan, allDeps)
}

// ApplyUpdates implements repositories.LocalUpdater for the clone-based pipeline.
// It scans the local filesystem for Terraform dependencies, determines upgrades
// using the provider API for tag resolution, writes changes to disk, and returns
// the PR metadata.
func (u *UpdaterRepository) ApplyUpdates(
	ctx context.Context,
	repoDir string,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) (*repositories.LocalUpdateResult, error) {
	logger.Infof("[terraform] Scanning local clone of %s/%s for Terraform dependencies",
		repo.Organization, repo.Name)

	allDeps := u.localScanAllDependencies(repoDir, opts.PathScope)
	if len(allDeps) == 0 {
		return nil, repositories.ErrNoUpdatesNeeded
	}

	plan := u.planUpgrades(ctx, provider, repo, allDeps, opts)
	logHeldUpgrades(repo, plan.held)
	logHeldCharts(repo, plan.heldCharts)
	upgrades := plan.upgrades
	if len(upgrades) == 0 {
		return nil, repositories.ErrNoUpdatesNeeded
	}

	logger.Infof("[terraform] %s/%s: found %d dependencies to upgrade (local)",
		repo.Organization, repo.Name, len(upgrades))

	fileChanges := applyUpgrades(upgrades, allDeps, localTestFiles(repoDir, opts.PathScope))
	if err := support.WriteFileChanges(repoDir, fileChanges); err != nil {
		return nil, err
	}

	support.LocalDependencyChangelogUpdate(repoDir, dependencyChanges(upgrades))

	return &repositories.LocalUpdateResult{
		BranchName:    generateBranchName(upgrades),
		CommitMessage: generateCommitMessage(upgrades),
		PRTitle:       generatePRTitle(upgrades),
		PRDescription: generatePRDescription(upgrades, plan.held, plan.heldCharts),
	}, nil
}

// localScanAllDependencies walks the local filesystem for the .tf and .hcl files scope
// includes and parses them for module, chart and container image dependencies. No upgrade is
// planned for a file outside the scope, and no changelog entry names it; the chart scan still
// reads every .tf file, because a module call in a file another pull request carries decides
// which chart version a release deploys.
func (u *UpdaterRepository) localScanAllDependencies(repoDir string, scope entities.PathScope) []depWithContent {
	var allDeps []depWithContent
	var tfSources []sourceFile

	tfFiles, err := support.WalkFilesByExtension(repoDir, ".tf")
	if err != nil {
		logger.Warnf("[terraform] Failed to walk .tf files: %v", err)
	}
	for _, relPath := range tfFiles {
		data, readErr := os.ReadFile(filepath.Join(repoDir, relPath))
		if readErr != nil {
			logger.Warnf("[terraform] Failed to read %s: %v", relPath, readErr)
			continue
		}
		content := string(data)
		tfSources = append(tfSources, sourceFile{path: relPath, content: content})
		if !scope.Includes(relPath) {
			continue
		}
		allDeps = append(allDeps, scanRegistryImagePins(content, relPath, nil)...)
		deps := scanTerraformFile(content, relPath)
		for _, dep := range deps {
			allDeps = append(allDeps, depWithContent{
				Dependency:  dep,
				FileContent: content,
				Kind:        depKindModule,
				Chart:       nil,
				Hold:        holdNone,
			})
		}
	}

	// Every .hcl file is read, in scope or not: a Terragrunt input in a file another pull
	// request carries still decides which chart version a root module deploys.
	hclFiles, hclErr := support.WalkFilesByExtension(repoDir, ".hcl")
	if hclErr != nil {
		logger.Warnf("[terraform] Failed to walk .hcl files: %v", hclErr)
	}
	var hclSources []sourceFile
	for _, relPath := range hclFiles {
		data, readErr := os.ReadFile(filepath.Join(repoDir, relPath))
		if readErr != nil {
			logger.Warnf("[terraform] Failed to read %s: %v", relPath, readErr)
			continue
		}
		hclSources = append(hclSources, sourceFile{path: relPath, content: string(data)})
	}
	allDeps = append(allDeps, scanChartPins(tfSources, hclSources, scope)...)

	for _, source := range hclSources {
		if scope.Includes(source.path) {
			allDeps = append(allDeps, scanImageFile(source.content, source.path)...)
		}
	}

	return allDeps
}

// scanAllDependencies lists .tf and .hcl files and parses them for module and
// chart dependencies (from .tf) and container image references (from .hcl).
func (u *UpdaterRepository) scanAllDependencies(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) []depWithContent {
	var allDeps []depWithContent
	var tfSources, hclSources []sourceFile

	// Scan .tf files for Terraform module references
	tfFiles, err := provider.ListFiles(ctx, repo, ".tf")
	if err != nil {
		logger.Warnf("[terraform] Failed to list .tf files: %v", err)
	}

	for _, f := range tfFiles {
		if f.IsDir {
			continue
		}
		content, contentErr := provider.GetFileContent(ctx, repo, f.Path)
		if contentErr != nil {
			logger.Warnf("[terraform] Failed to read %s: %v", f.Path, contentErr)
			continue
		}

		tfSources = append(tfSources, sourceFile{path: f.Path, content: content})
		allDeps = append(allDeps, scanRegistryImagePins(content, f.Path, nil)...)
		deps := scanTerraformFile(content, f.Path)
		for _, dep := range deps {
			allDeps = append(allDeps, depWithContent{
				Dependency:  dep,
				FileContent: content,
				Kind:        depKindModule,
				Chart:       nil,
				Hold:        holdNone,
			})
		}
	}

	// Scan .hcl files for container image references (Terragrunt), and keep them for the
	// Terragrunt inputs of the chart scan
	hclFiles, hclErr := provider.ListFiles(ctx, repo, ".hcl")
	if hclErr != nil {
		logger.Warnf("[terraform] Failed to list .hcl files: %v", hclErr)
	}

	for _, f := range hclFiles {
		// A file whose pins deploy nothing holds no Terragrunt input either, and is not
		// fetched at all.
		if f.IsDir || !deploysImagePins(f.Path) {
			continue
		}
		content, contentErr := provider.GetFileContent(ctx, repo, f.Path)
		if contentErr != nil {
			logger.Warnf("[terraform] Failed to read %s: %v", f.Path, contentErr)
			continue
		}

		hclSources = append(hclSources, sourceFile{path: f.Path, content: content})
		allDeps = append(allDeps, scanImageFile(content, f.Path)...)
	}
	allDeps = append(allDeps, scanChartPins(tfSources, hclSources, entities.NewPathScope(nil, ""))...)

	return allDeps
}

// upgradePlan is what a scan decided: the pins to move, the newer image tags left out, and
// the chart pins left where they are.
type upgradePlan struct {
	upgrades   []upgradeTask
	held       []heldUpgrade
	heldCharts []heldChart
}

// planUpgrades resolves each dependency's tags and decides which pins move, and where.
//
// A module moves to the newest released tag, as it always has. An image pin moves to the
// newest tag the imagePlanner accepts, and the newer tags it does not accept are kept in the
// plan so the log and the pull request can say so. A chart pin moves to the newest version
// its repository publishes that the chartPlanner accepts; it never reaches the organization's
// repositories, whose tags version nothing a chart repository publishes.
func (u *UpdaterRepository) planUpgrades(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	allDeps []depWithContent,
	opts entities.UpdateOptions,
) upgradePlan {
	resolver := newSourceResolver(provider, repo)
	images := newImagePlanner(u.registry, opts.ImageRegistries, repo, opts.AllowMajorUpdates)
	charts := chartPlanner{index: u.charts, allowMajor: opts.AllowMajorUpdates}
	sources := make(map[sourceKey]resolvedSource)

	var plan upgradePlan
	others := plan.addRegistryImages(ctx, newRegistryImagePlanner(u.images, opts, repo), allDeps)
	for _, dc := range others {
		if dc.Kind == depKindChart {
			task, held := charts.plan(ctx, dc)
			if held != nil {
				plan.heldCharts = append(plan.heldCharts, *held)
			}
			if task != nil {
				plan.upgrades = append(plan.upgrades, *task)
			}
			continue
		}

		key := sourceKey{source: dc.Dependency.Source, kind: dc.Kind}
		resolved, seen := sources[key]
		if !seen {
			resolved = resolveSource(ctx, provider, resolver, key)
			sources[key] = resolved
		}
		if len(resolved.tags) == 0 {
			continue
		}

		var newVersion string
		if dc.Kind == depKindImage {
			var held []heldUpgrade
			newVersion, held = images.choose(ctx, dc.Dependency, dc.Hold, resolved.released)
			plan.held = append(plan.held, held...)
		} else if isNewerVersion(dc.Dependency.CurrentVer, resolved.latestVersion, opts.AllowMajorUpdates) {
			newVersion = resolved.latestVersion
		}
		if newVersion == "" || newVersion == dc.Dependency.CurrentVer {
			continue
		}

		plan.upgrades = append(plan.upgrades, upgradeTask{
			dep:         dc.Dependency,
			newVersion:  newVersion,
			fileContent: dc.FileContent,
			kind:        dc.Kind,
			chart:       nil,
		})
	}

	return plan
}

// resolveSource reads the tags of the repository a source names and works out which of them
// are released.
func resolveSource(
	ctx context.Context,
	provider repositories.ProviderRepository,
	resolver *sourceResolver,
	key sourceKey,
) resolvedSource {
	tags, depRepo := resolver.resolve(ctx, key)
	if len(tags) == 0 {
		return resolvedSource{tags: nil, depRepo: depRepo, released: nil, latestVersion: ""}
	}

	released := releasedTags(ctx, provider, depRepo, tags)
	return resolvedSource{tags: tags, depRepo: depRepo, released: released, latestVersion: released[0]}
}

// createUpgradePR creates a branch with changes and opens a PR.
func (u *UpdaterRepository) createUpgradePR(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
	plan upgradePlan,
	pins []depWithContent,
) ([]entities.PullRequest, error) {
	upgrades := plan.upgrades
	branchName := generateBranchName(upgrades)
	if support.PullRequestOpen(ctx, provider, repo, updaterName, branchName) {
		return []entities.PullRequest{}, nil
	}

	fileChanges := applyUpgrades(upgrades, pins, remoteTestFiles(ctx, provider, repo))
	fileChanges = appendChangelogEntry(ctx, provider, repo, upgrades, fileChanges)

	return support.PushChangesAndOpenPullRequest(ctx, provider, repo, opts, support.BranchPullRequest{
		LogPrefix:     updaterName,
		BranchName:    branchName,
		Title:         generatePRTitle(upgrades),
		Description:   generatePRDescription(upgrades, plan.held, plan.heldCharts),
		CommitMessage: generateCommitMessage(upgrades),
		Changes:       fileChanges,
	})
}

// --- internal types ---

type depWithContent struct {
	Dependency  entities.Dependency
	FileContent string
	Kind        depKind
	// Chart is where a chart pin is written and what reads it; nil for any other kind.
	Chart *chartPin
	// Hold is what the hold markers on an image pin's line ask of it; holdNone for any other
	// kind, a chart pin carrying its own in Chart.
	Hold pinHold
	// Image is the literal an image pinned by its full reference is written as; nil for any
	// other kind.
	Image *registryImagePin
}

type upgradeTask struct {
	dep         entities.Dependency
	newVersion  string
	fileContent string
	kind        depKind
	// chart is what a chart upgrade moves besides the version; nil for any other kind.
	chart *chartUpgrade
	// image is the literal an upgrade of an image pinned by its full reference rewrites; nil for
	// any other kind.
	image *registryImageUpgrade
}

// --- scanning ---

func scanTerraformFile(content, filePath string) []entities.Dependency {
	parser := hclparse.NewParser()

	file, diags := parser.ParseHCL([]byte(content), filePath)
	if diags.HasErrors() || file == nil {
		return scanWithRegex(content, filePath)
	}

	body := file.Body
	if body == nil {
		return nil
	}

	bodyContent, _, partialDiags := body.PartialContent(&hcl.BodySchema{
		Blocks: []hcl.BlockHeaderSchema{
			{Type: terraformBlockModule, LabelNames: []string{"name"}},
		},
	})
	if partialDiags.HasErrors() {
		return scanWithRegex(content, filePath)
	}

	var deps []entities.Dependency
	for _, block := range bodyContent.Blocks {
		if block.Type != terraformBlockModule {
			continue
		}

		moduleName := ""
		if len(block.Labels) > 0 {
			moduleName = block.Labels[0]
		}

		attrs, _ := block.Body.JustAttributes()
		sourceAttr, hasSource := attrs["source"]
		if !hasSource {
			continue
		}

		sourceVal, sourceDiags := sourceAttr.Expr.Value(&hcl.EvalContext{})
		if sourceDiags.HasErrors() || sourceVal.Type() != cty.String {
			continue
		}

		source := sourceVal.AsString()
		if !isGitModule(source) {
			continue
		}

		version := extractVersion(source)
		if version == "" {
			continue
		}

		cleanSource := removeVersionFromSource(source)
		deps = append(deps, entities.Dependency{
			Name:       moduleName,
			Source:     cleanSource,
			CurrentVer: version,
			FilePath:   filePath,
			Line:       block.DefRange.Start.Line,
		})
	}

	return deps
}

func scanWithRegex(content, filePath string) []entities.Dependency {
	var deps []entities.Dependency

	modulePattern := regexp.MustCompile(
		`(?s)module\s+"([^"]+)"\s*\{[^}]*source\s*=\s*"([^"]+)"`,
	)
	matches := modulePattern.FindAllStringSubmatchIndex(content, -1)

	for _, match := range matches {
		if len(match) < minMatchLen {
			continue
		}

		moduleName := content[match[2]:match[3]]
		source := content[match[4]:match[5]]

		if !isGitModule(source) {
			continue
		}

		version := extractVersion(source)
		if version == "" {
			continue
		}

		cleanSource := removeVersionFromSource(source)
		lineNum := strings.Count(content[:match[0]], "\n") + 1

		deps = append(deps, entities.Dependency{
			Name:       moduleName,
			Source:     cleanSource,
			CurrentVer: version,
			FilePath:   filePath,
			Line:       lineNum,
		})
	}

	return deps
}

// imagePinPattern is an image pinned by bare name in a Terragrunt .hcl file, such as
// `api_image = "api:1.4.0"`: the variable, the image and its tag.
var imagePinPattern = regexp.MustCompile(`(\w+_image)\s*=\s*"([a-zA-Z0-9][a-zA-Z0-9._-]*):([^"]+)"`)

const (
	// testFileSuffix ends the name of a Terraform test file, which `terraform test` runs and
	// nothing deploys.
	testFileSuffix = ".tftest.hcl"
	// mockFileSuffix ends the name of a Terraform mock data file, which only the mock
	// providers of `terraform test` load.
	mockFileSuffix = ".tfmock.hcl"
)

// scanHCLFile parses a Terragrunt .hcl file for container image references.
// It detects patterns like: api_image = "api:1.4.0"
// where the image name corresponds to a repository in the same organisation
// and the tag after the colon is a Git tag / semver version. Each pin carries the hold
// markers of the comment that follows it on its line. A file that deploys nothing has no
// pins (deploysImagePins).
func scanHCLFile(content, filePath string) []depWithContent {
	if !deploysImagePins(filePath) {
		return nil
	}

	var deps []depWithContent
	for _, match := range imagePinPattern.FindAllStringSubmatchIndex(content, -1) {
		varName := content[match[2]:match[3]]
		imageName := content[match[4]:match[5]]
		version := content[match[6]:match[7]]

		// Skip non-semver tags like "latest"
		if !isSemverLike(version) {
			continue
		}

		deps = append(deps, depWithContent{
			Dependency: entities.Dependency{
				Name:       varName,
				Source:     imageName,
				CurrentVer: version,
				LatestVer:  "",
				FilePath:   filePath,
				Line:       strings.Count(content[:match[0]], "\n") + 1,
			},
			FileContent: content,
			Kind:        depKindImage,
			Chart:       nil,
			Hold:        holdOn(content, match[1]),
		})
	}

	return deps
}

// scanImageFile returns the image pins of an .hcl file: those it pins by bare name, read as the
// organization's own images (scanHCLFile), and those it pins by their full reference. A literal
// the first kind reads is never read as the second.
func scanImageFile(content, filePath string) []depWithContent {
	deps := scanHCLFile(content, filePath)
	return append(deps, scanRegistryImagePins(content, filePath, claimedImageLiterals(content))...)
}

// deploysImagePins reports whether the image pins of the .hcl file at filePath deploy
// anything. A Terraform test file (`*.tftest.hcl`) pins what its assertions expect, its mock
// data (`*.tfmock.hcl`) what its mock providers return, and a file under a directory of
// examples or tests (inShowcase) shows or checks a stack: moving their pins deploys nothing
// and breaks the assertions that read them.
func deploysImagePins(filePath string) bool {
	slashed := filepath.ToSlash(filePath)
	base := path.Base(slashed)
	if strings.HasSuffix(base, testFileSuffix) || strings.HasSuffix(base, mockFileSuffix) {
		return false
	}
	return !inShowcase(path.Dir(slashed))
}

// isSemverLike returns true if the version string looks like a semantic
// version (e.g. "1.2.3", "v0.7.0"). It rejects tags like "latest".
func isSemverLike(version string) bool {
	return semver.IsValid(normalizeVersion(version))
}

// --- source helpers ---

func isGitModule(source string) bool {
	return strings.HasPrefix(source, "git::") ||
		strings.HasPrefix(source, "git@") ||
		strings.Contains(source, "github.com") ||
		strings.Contains(source, "gitlab.com") ||
		strings.Contains(source, "bitbucket.org") ||
		strings.Contains(source, "dev.azure.com") ||
		strings.Contains(source, "_git/")
}

func extractVersion(source string) string {
	refPattern := regexp.MustCompile(`\?ref=([^&\s]+)`)
	if matches := refPattern.FindStringSubmatch(source); len(matches) > 1 {
		return matches[1]
	}
	refPattern2 := regexp.MustCompile(`ref=([^&\s"]+)`)
	if matches := refPattern2.FindStringSubmatch(source); len(matches) > 1 {
		return matches[1]
	}
	return ""
}

func removeVersionFromSource(source string) string {
	refPattern := regexp.MustCompile(`\?ref=[^&\s"]+`)
	return refPattern.ReplaceAllString(source, "")
}

// dependencyName is how a pull request and a changelog name what an upgrade moves: a chart
// by its name, a module or an image by the last segment of its source.
func dependencyName(task upgradeTask) string {
	if task.kind == depKindChart {
		return task.dep.Name
	}
	return extractRepoName(task.dep.Source)
}

func extractRepoName(source string) string {
	parts := strings.Split(source, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return source
}

// --- version helpers ---

// isNewerVersion reports whether newVersion is an upgrade this run may take.
//
// allowMajorUpdates is threaded in rather than defaulted: a provider or module
// constraint crossing a major is exactly what `allow_major_updates: false` is
// for, and this is the only place terraform decides it.
//
// The non-semver fallback compares strings, which cannot answer the major
// question at all, so a repository that refuses majors also refuses those --
// leaving a pin alone is the safe direction when the comparison is unreliable.
func isNewerVersion(current, newVersion string, allowMajorUpdates bool) bool {
	cur := normalizeVersion(current)
	nv := normalizeVersion(newVersion)
	if semver.IsValid(cur) && semver.IsValid(nv) {
		if semver.Compare(nv, cur) <= 0 {
			return false
		}

		return allowMajorUpdates || semver.Major(nv) == semver.Major(cur)
	}

	return allowMajorUpdates && newVersion > current
}

func normalizeVersion(version string) string {
	version = strings.TrimSpace(version)
	if strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}

// --- upgrade application ---

// applyUpgrades rewrites the pins tasks move, then the identical literals of the tests of the
// modules whose pins moved (see pairTestLiterals). pins is every pin the scan found, which
// tells a literal another pin also holds apart from one only a moved pin holds.
func applyUpgrades(tasks []upgradeTask, pins []depWithContent, tests *testFileSource) []entities.FileChange {
	// Group by file path
	fileContent := make(map[string]string)
	for _, t := range tasks {
		if _, ok := fileContent[t.dep.FilePath]; !ok {
			fileContent[t.dep.FilePath] = t.fileContent
		}
	}

	// Chart versions are rewritten by position, so before anything else can move them
	applyChartUpgrades(fileContent, tasks)

	// Apply each other upgrade to the file content, dispatching by dependency kind
	for _, t := range tasks {
		content := fileContent[t.dep.FilePath]
		switch t.kind {
		case depKindImage:
			content = applyImageVersionUpgrade(content, t.dep, t.newVersion)
		case depKindRegistryImage:
			content = applyRegistryImageUpgrade(content, t)
		case depKindModule:
			content = applyVersionUpgrade(content, t.dep, t.newVersion)
		case depKindChart:
			continue
		}
		fileContent[t.dep.FilePath] = content
	}

	// Every kind that rewrites a pin in a .tf file lists its edits here, so the module's tests
	// follow them in one pass.
	pairTestLiterals(fileContent, append(chartEdits(tasks), imageEdits(tasks)...), pins, tasks, tests)

	var changes []entities.FileChange
	for path, content := range fileContent {
		changes = append(changes, entities.FileChange{
			Path:       path,
			Content:    content,
			ChangeType: "edit",
		})
	}
	return changes
}

func applyVersionUpgrade(
	content string,
	dep entities.Dependency,
	newVersion string,
) string {
	oldSource := buildSourceWithVersion(dep.Source, dep.CurrentVer)
	newSource := buildSourceWithVersion(dep.Source, newVersion)
	if strings.Contains(content, oldSource) {
		return strings.Replace(content, oldSource, newSource, 1)
	}

	// Regex-based fallback
	pattern := regexp.MustCompile(
		`(module\s+"` + regexp.QuoteMeta(dep.Name) +
			`"\s*\{[^}]*source\s*=\s*"[^"]*\?ref=)` +
			regexp.QuoteMeta(dep.CurrentVer) + `([^"]*")`,
	)
	if pattern.MatchString(content) {
		return pattern.ReplaceAllString(content, "${1}"+newVersion+"${2}")
	}

	refPattern := regexp.MustCompile(
		`(\?ref=)` + regexp.QuoteMeta(dep.CurrentVer) + `([^&"\s]*)`,
	)
	return refPattern.ReplaceAllStringFunc(content, func(match string) string {
		return strings.Replace(match, dep.CurrentVer, newVersion, 1)
	})
}

// applyImageVersionUpgrade replaces a container image version reference
// in a Terragrunt .hcl file. The format is "image-name:oldVersion" →
// "image-name:newVersion". The reference on the pin's own line is the one rewritten, so a
// pin a hold marker keeps is never moved in place of another pinning the same image and tag
// further down the file.
func applyImageVersionUpgrade(
	content string,
	dep entities.Dependency,
	newVersion string,
) string {
	old := dep.Source + ":" + dep.CurrentVer
	replacement := dep.Source + ":" + newVersion
	if start, end, ok := lineBounds(content, dep.Line); ok {
		quoted := `"` + old + `"`
		if offset := strings.Index(content[start:end], quoted); offset >= 0 {
			at := start + offset
			return content[:at] + `"` + replacement + `"` + content[at+len(quoted):]
		}
	}
	if strings.Contains(content, old) {
		return strings.Replace(content, old, replacement, 1)
	}

	// Regex fallback: match the variable assignment pattern
	pattern := regexp.MustCompile(
		`(` + regexp.QuoteMeta(dep.Name) + `\s*=\s*"` +
			regexp.QuoteMeta(dep.Source) + `:)` +
			regexp.QuoteMeta(dep.CurrentVer) + `(")`,
	)
	return pattern.ReplaceAllString(content, "${1}"+newVersion+"${2}")
}

// lineBounds returns where the 1-based line starts and ends in content, its newline left
// out, and false when content has no such line.
func lineBounds(content string, line int) (int, int, bool) {
	if line < 1 {
		return 0, 0, false
	}
	start := 0
	for range line - 1 {
		newline := strings.IndexByte(content[start:], '\n')
		if newline < 0 {
			return 0, 0, false
		}
		start += newline + 1
	}
	end := len(content)
	if newline := strings.IndexByte(content[start:], '\n'); newline >= 0 {
		end = start + newline
	}
	return start, end, true
}

func buildSourceWithVersion(source, version string) string {
	if strings.Contains(source, "?ref=") {
		pattern := regexp.MustCompile(`\?ref=[^&"\s]+`)
		return pattern.ReplaceAllString(source, "?ref="+version)
	}
	if strings.Contains(source, "?") {
		return source + "&ref=" + version
	}
	return source + "?ref=" + version
}

// --- tag resolution ---

// resolvedSource holds the tags, the repository entity, and the changelog-validated
// versions for a dependency source: every released tag, newest first as the provider
// sorted them, and the first of them. They are computed once per unique source to avoid
// repeated CHANGELOG API calls.
type resolvedSource struct {
	tags          []string
	depRepo       *entities.Repository
	released      []string
	latestVersion string
}

// resolveTagsForSource returns the tags of the repository a module source names, and that
// repository: the first one in the organization carrying the source's last path segment.
func resolveTagsForSource(
	ctx context.Context,
	provider repositories.ProviderRepository,
	currentRepo entities.Repository,
	source string,
) ([]string, *entities.Repository) {
	return newSourceResolver(provider, currentRepo).resolve(ctx, sourceKey{source: source, kind: depKindModule})
}

// versionHeadingRegex matches Keep-a-Changelog version headings like ## [1.2.3].
var versionHeadingRegex = regexp.MustCompile(`(?m)^\s*##\s*\[([^\]]+)\]`)

// stripVersionPrefix removes a leading "v" or "V" prefix from a version string
// so that tags like "v1.2.3" and changelog headings like "1.2.3" can be
// compared consistently.
func stripVersionPrefix(v string) string {
	return strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
}

// extractChangelogVersions parses a CHANGELOG.md and returns the set of
// normalized version strings that appear as release headings (e.g., ## [1.2.3]).
func extractChangelogVersions(content string) map[string]bool {
	versions := make(map[string]bool)
	for _, match := range versionHeadingRegex.FindAllStringSubmatch(content, -1) {
		if match[1] != "Unreleased" {
			versions[stripVersionPrefix(match[1])] = true
		}
	}
	return versions
}

// findLatestChangelogVersion iterates through tags (sorted descending by
// semver) and returns the first one documented in the dependency repo's
// CHANGELOG.md. Falls back to tags[0] when no changelog exists or no tags
// match, to avoid breaking repos that don't follow the changelog convention.
func findLatestChangelogVersion(
	ctx context.Context,
	provider repositories.ProviderRepository,
	depRepo *entities.Repository,
	tags []string,
) string {
	return releasedTags(ctx, provider, depRepo, tags)[0]
}

// releasedTags returns, in their order, the tags the dependency repo's CHANGELOG.md
// documents as releases. It returns every tag when there is no changelog, it lists no
// version, or no tag matches one, to avoid breaking repos that don't follow the changelog
// convention. tags must not be empty, and neither is the result.
func releasedTags(
	ctx context.Context,
	provider repositories.ProviderRepository,
	depRepo *entities.Repository,
	tags []string,
) []string {
	if depRepo == nil || !provider.HasFile(ctx, *depRepo, "CHANGELOG.md") {
		return tags
	}

	content, err := provider.GetFileContent(ctx, *depRepo, "CHANGELOG.md")
	if err != nil {
		logger.Warnf("[terraform] Failed to read CHANGELOG.md from %s: %v", depRepo.Name, err)
		return tags
	}

	versions := extractChangelogVersions(content)
	if len(versions) == 0 {
		return tags
	}

	var released []string
	for _, tag := range tags {
		if versions[stripVersionPrefix(tag)] {
			released = append(released, tag)
		}
	}
	if len(released) > 0 {
		return released
	}

	logger.Warnf("[terraform] No tags from %s match any CHANGELOG version, using latest tag", depRepo.Name)
	return tags
}

// --- PR text generation ---

// distinctUpgrades keeps the first task of each chart moving to each version: a chart pinned
// at several places along one chain moves at each of them, and is still one upgrade. Every
// other task is kept.
func distinctUpgrades(tasks []upgradeTask) []upgradeTask {
	distinct := make([]upgradeTask, 0, len(tasks))
	seen := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		key := task.dep.Name + "\x00" + task.newVersion
		if task.kind != depKindChart {
			distinct = append(distinct, task)
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		distinct = append(distinct, task)
	}
	return distinct
}

func generateBranchName(tasks []upgradeTask) string {
	tasks = distinctUpgrades(tasks)
	if len(tasks) == 1 {
		return fmt.Sprintf(
			branchSingleFmt,
			dependencyName(tasks[0]),
			tasks[0].newVersion,
		)
	}
	return fmt.Sprintf(branchBatchFmt, len(tasks))
}

func generateCommitMessage(tasks []upgradeTask) string {
	tasks = distinctUpgrades(tasks)
	if len(tasks) == 1 {
		return fmt.Sprintf(
			"chore(deps): upgraded `%s` from `%s` to `%s`",
			dependencyName(tasks[0]),
			tasks[0].dep.CurrentVer,
			tasks[0].newVersion,
		)
	}
	return fmt.Sprintf(
		"chore(deps): upgraded %d Terraform dependencies",
		len(tasks),
	)
}

func generatePRTitle(tasks []upgradeTask) string {
	tasks = distinctUpgrades(tasks)
	if len(tasks) == 1 {
		return fmt.Sprintf(
			"chore(deps): updated `%s` to `%s`",
			dependencyName(tasks[0]),
			tasks[0].newVersion,
		)
	}
	return fmt.Sprintf(
		"chore(deps): updated %d Terraform dependencies",
		len(tasks),
	)
}

// appendChangelogEntry records the Terraform dependency upgrades in the target
// repo's changelog and appends the resulting file to the change set. The
// format -- Keep a Changelog or chlog fragments -- is decided by the shared
// helper from what the repository itself commits.
func appendChangelogEntry(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	upgrades []upgradeTask,
	fileChanges []entities.FileChange,
) []entities.FileChange {
	return support.RemoteChangelogChanges(
		ctx, provider, repo, changelogEntries(upgrades), fileChanges)
}

// changelogEntries renders one Keep a Changelog bullet per dependency: the upgrades of one
// dependency at several places -- a chart along its chain, a module called from several
// files -- are folded into one.
func changelogEntries(upgrades []upgradeTask) []string {
	changes := support.FoldDependencyChanges(dependencyChanges(upgrades))
	entries := make([]string, 0, len(changes))
	for _, change := range changes {
		entries = append(entries, fmt.Sprintf(
			"- changed the %s `%s` from `%s` to `%s`", change.Subject, change.Name, change.From, change.To,
		))
	}
	return entries
}

// dependencyChanges states every upgrade as a dependency change for the
// changelog writer, which names them several to a line and merges a module the
// pending section already mentions. A module is named by the last segment of its
// source, as the per-upgrade statements always named it, and a chart by its name.
func dependencyChanges(upgrades []upgradeTask) []entities.DependencyChange {
	changes := make([]entities.DependencyChange, 0, len(upgrades))
	for _, up := range upgrades {
		changes = append(changes, entities.DependencyChange{
			Subject: kindDescriptions[up.kind].subject,
			Name:    dependencyName(up),
			From:    up.dep.CurrentVer,
			To:      up.newVersion,
		})
	}
	return changes
}

// generatePRDescription renders the pull request body: the upgrades, the chart upgrades with
// the application each chart deploys, then what it leaves out and why.
func generatePRDescription(tasks []upgradeTask, held []heldUpgrade, heldCharts []heldChart) string {
	var sb strings.Builder
	sb.WriteString("## Summary\n\n")

	others := slices.DeleteFunc(slices.Clone(tasks), func(t upgradeTask) bool { return t.kind == depKindChart })
	chartIntro := "This PR upgrades the following Helm charts:\n\n"
	if len(others) > 0 || len(others) == len(tasks) {
		writeUpgradeSummary(&sb, others)
		chartIntro = "\n### Helm charts\n\n"
	}
	sb.WriteString(chartUpgradesSection(tasks, chartIntro))

	sb.WriteString(heldUpgradesSection(held, heldCharts))
	sb.WriteString("\n---\n")
	sb.WriteString("*This PR was automatically created by [autoupdate](https://github.com/rios0rios0/autoupdate)*\n")
	return sb.String()
}

// writeUpgradeSummary renders the module and image upgrades: a table when they are few, a
// count of each kind otherwise.
func writeUpgradeSummary(sb *strings.Builder, tasks []upgradeTask) {
	if len(tasks) <= maxDetailedUpgrades {
		sb.WriteString("This PR upgrades the following Terraform dependencies:\n\n")
		sb.WriteString("| Name | Type | Current Version | New Version | File |\n")
		sb.WriteString("|------|------|-----------------|-------------|------|\n")
		for _, t := range tasks {
			fmt.Fprintf(sb, "| %s | %s | %s | %s | %s |\n",
				dependencyName(t),
				kindDescriptions[t.kind].label,
				t.dep.CurrentVer,
				t.newVersion,
				t.dep.FilePath)
		}
		return
	}

	moduleCount, imageCount := countByKind(tasks)
	fmt.Fprintf(sb, "This PR upgrades **%d** Terraform dependencies:\n\n", len(tasks))
	if moduleCount > 0 {
		fmt.Fprintf(sb, "- **%d** module upgrades\n", moduleCount)
	}
	if imageCount > 0 {
		fmt.Fprintf(sb, "- **%d** container image upgrades\n", imageCount)
	}
}

// countByKind counts how many tasks are module upgrades and how many image upgrades. Chart
// upgrades are counted by neither: they are always listed in a table of their own.
// Returns (moduleCount, imageCount).
func countByKind(tasks []upgradeTask) (int, int) {
	var moduleCount, imageCount int
	for _, t := range tasks {
		switch t.kind {
		case depKindModule:
			moduleCount++
		case depKindImage, depKindRegistryImage:
			imageCount++
		case depKindChart:
		}
	}
	return moduleCount, imageCount
}
