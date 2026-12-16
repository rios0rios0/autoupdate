package dockerfile

import (
	"context"
	"io"
	"net/http"
	"sort"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

// ErrAptNotFound is exported for testing.
var ErrAptNotFound = errAptNotFound

// CompareDebVersions is exported for testing. It reports false when either
// version is not one dpkg would accept.
func CompareDebVersions(a, b string) (int, bool) {
	left, leftValid := parseDebVersion(a)
	right, rightValid := parseDebVersion(b)
	if !leftValid || !rightValid {
		return 0, false
	}
	return compareDebVersions(left, right), true
}

// AptPinResult is a simplified aptPin for testing.
type AptPinResult struct {
	Pkg       string
	Current   string
	Line      int
	ArgName   string
	HoldAll   bool
	HoldMajor bool
	Sources   []string
	Archs     []string
	Unread    []string
}

// AptSkipResult is a simplified aptSkip for testing.
type AptSkipResult struct {
	Pkg    string
	Line   int
	Reason string
}

// ScanAptPins is exported for testing.
func ScanAptPins(content, filePath string) ([]AptPinResult, []AptSkipResult) {
	pins, skips := scanAptPins(content, filePath)
	pinResults := make([]AptPinResult, 0, len(pins))
	for _, pin := range pins {
		result := AptPinResult{
			Pkg: pin.pkg, Current: pin.current, Line: pin.line, ArgName: pin.argName,
			HoldAll: pin.holdAll, HoldMajor: pin.holdMajor, Archs: pin.stage.archs, Unread: pin.stage.unreadable,
		}
		for _, group := range pin.stage.groups {
			result.Sources = append(result.Sources, group.label)
		}
		pinResults = append(pinResults, result)
	}
	skipResults := make([]AptSkipResult, 0, len(skips))
	for _, skip := range skips {
		skipResults = append(skipResults, AptSkipResult{Pkg: skip.pkg, Line: skip.line, Reason: skip.reason})
	}
	return pinResults, skipResults
}

// AptSourceResult is a simplified aptSourceGroup for testing.
type AptSourceResult struct {
	Label string
	Archs []string
}

// ParseSourceContent is exported for testing.
func ParseSourceContent(text string) ([]AptSourceResult, string) {
	groups, reason := parseSourceContent(text)
	results := make([]AptSourceResult, 0, len(groups))
	for _, group := range groups {
		results = append(results, AptSourceResult{Label: group.label, Archs: group.archs})
	}
	return results, reason
}

// BaseDistroOf is exported for testing.
func BaseDistroOf(image string) (string, string, bool) {
	distro, certain := baseDistroOf(image)
	if !certain {
		return "", "", false
	}
	return distro.name, distro.codename, true
}

// SetAptFetchFunc overrides how apt repository files are opened, for testing.
// It returns a cleanup function that restores the original.
func SetAptFetchFunc(fn func(ctx context.Context, url string) (io.ReadCloser, error)) func() {
	original := aptFetchFunc
	aptFetchFunc = fn
	return func() { aptFetchFunc = original }
}

// AptUpgradeResult is a simplified aptUpgrade for testing.
type AptUpgradeResult struct {
	Pkg    string
	From   string
	To     string
	File   string
	Source string
}

// DetermineAptUpgrades is exported for testing. It returns the upgrades and the
// content of every file they change.
func DetermineAptUpgrades(
	ctx context.Context, files map[string]string, allowMajorUpdates bool,
) ([]AptUpgradeResult, map[string]string) {
	sources := make([]dockerfileSource, 0, len(files))
	for filePath, content := range files {
		sources = append(sources, dockerfileSource{path: filePath, content: content})
	}
	sort.Slice(sources, func(a, b int) bool { return sources[a].path < sources[b].path })

	upgrades := determineAptUpgrades(ctx, sources, allowMajorUpdates)
	results := make([]AptUpgradeResult, 0, len(upgrades))
	for _, upgrade := range upgrades {
		results = append(results, AptUpgradeResult{
			Pkg: upgrade.pin.pkg, From: upgrade.pin.current, To: upgrade.target,
			File: upgrade.pin.filePath, Source: upgrade.source,
		})
	}

	changed := map[string]string{}
	for _, change := range planFileChanges(sources, dockerfilePlan{apt: upgrades}) {
		changed[change.Path] = change.Content
	}
	return results, changed
}

// PlanText is the text of a plan, exported for testing.
type PlanText struct {
	Branch      string
	Commit      string
	Title       string
	Description string
	Changelog   []string
	Changes     []entities.DependencyChange
}

// NewAptUpgrade builds an apt upgrade for testing.
func NewAptUpgrade(pkg, from, to, filePath, source string) AptUpgradeResult {
	return AptUpgradeResult{Pkg: pkg, From: from, To: to, File: filePath, Source: source}
}

// PlanTextOf renders the text of a plan of base image and apt upgrades.
func PlanTextOf(images []UpgradeTask, apt []AptUpgradeResult) PlanText {
	plan := dockerfilePlan{images: images}
	for _, upgrade := range apt {
		plan.apt = append(plan.apt, aptUpgrade{
			pin:    aptPin{pkg: upgrade.Pkg, current: upgrade.From, filePath: upgrade.File},
			target: upgrade.To,
			source: upgrade.Source,
		})
	}
	return PlanText{
		Branch:      plan.branchName(),
		Commit:      plan.commitMessage(),
		Title:       plan.title(),
		Description: plan.description(),
		Changelog:   plan.changelogEntries(),
		Changes:     plan.dependencyChanges(),
	}
}

// SetAptHTTPClient overrides the client indexes are read with, for testing.
// It returns a cleanup function that restores the original.
func SetAptHTTPClient(client *http.Client) func() {
	original := aptHTTPClient
	aptHTTPClient = func() *http.Client { return client }
	return func() { aptHTTPClient = original }
}

// FetchAptFile is exported for testing.
func FetchAptFile(ctx context.Context, url string) (io.ReadCloser, error) {
	return fetchAptFile(ctx, url)
}
