package terraform

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/support"
)

// errNoRegistryClient is what a registry check reports when the updater was built without a
// way to ask a registry.
var errNoRegistryClient = errors.New("no registry client is configured")

// plainVersionPattern is the only shape an image pin is moved from or to: dotted numbers,
// with an optional leading `v`. A pre-release, a suffix such as `-alpine` or a word is a
// choice the file made, never a candidate.
var plainVersionPattern = regexp.MustCompile(`^[vV]?\d+(?:\.\d+)*$`)

// heldReason says why a newer tag was not applied to an image pin.
type heldReason int

const (
	// heldNotInRegistry: a registry the file pulls from does not hold the tag.
	heldNotInRegistry heldReason = iota
	// heldUnverified: a registry the file pulls from could not be asked.
	heldUnverified
	// heldMajor: the tag is on a newer major, and allow_major_updates is off.
	heldMajor
	// heldByComment: an `autoupdate:hold` comment keeps the pin where it is.
	heldByComment
	// heldOnMajorByComment: the tag is on a newer major, and an `autoupdate:hold-major`
	// comment keeps the pin on its own.
	heldOnMajorByComment
	// heldNoDigest: the pin carries a digest, and the newer tag's could not be resolved.
	heldNoDigest
	// heldMinor: the tag is on a newer minor of the pin's major, which a tag written to its
	// patch only moves to when majors are allowed.
	heldMinor
)

// heldUpgrade is a newer tag an image pin was not moved to.
type heldUpgrade struct {
	dep       entities.Dependency
	candidate string
	reason    heldReason
	registry  string
}

// describe says why the tag was not applied, for the log and the pull request.
func (h heldUpgrade) describe() string {
	switch h.reason {
	case heldNotInRegistry:
		return fmt.Sprintf("`%s` does not hold it", h.registry)
	case heldUnverified:
		return fmt.Sprintf("`%s` could not be asked whether it holds it", h.registry)
	case heldMajor:
		return "it is a new major version, and `allow_major_updates` is off"
	case heldByComment:
		return heldByCommentReason
	case heldOnMajorByComment:
		return heldOnMajorByCommentReason
	case heldMinor:
		return "it is a new minor version of a tag pinned to its patch, which moves only within its minor " +
			"while majors are refused"
	case heldNoDigest:
		return fmt.Sprintf("its digest could not be resolved on `%s`, and the pin carries one", h.registry)
	}
	return "it was not applied"
}

// registryListing is what one registry answered for one image.
type registryListing struct {
	tags map[string]struct{}
	err  error
}

// registryLookup identifies a listing in the planner's cache.
type registryLookup struct {
	registry   string
	repository string
}

// imagePlanner chooses the tag each image pin of one repository moves to.
//
// Nothing in a pull request builds or runs a pinned image -- a Terragrunt plan only passes
// the string along -- so the checks that make an unattended upgrade safe elsewhere never see
// it. When the operator names the registry the file pulls from (image_registries), the tag
// must therefore be one that registry holds: the repository's tags say what was released,
// not what was published, and a pin naming an image that was never pushed fails only once a
// cluster tries to pull it.
//
// Whether a pin may cross a major is allow_major_updates' question, as it is for every other
// updater. A tag written with more or fewer parts than the pin is an ordinary candidate: an
// image that starts appending a build number to the upstream version it follows publishes
// its next release that way, and holding the pin back cut such an image off from every
// later release.
type imagePlanner struct {
	client     repositories.ImageRegistryRepository
	rules      []entities.ImageRegistryRule
	repo       entities.Repository
	allowMajor bool
	listings   map[registryLookup]registryListing
}

// newImagePlanner returns a planner for repo's image pins.
func newImagePlanner(
	client repositories.ImageRegistryRepository,
	rules []entities.ImageRegistryRule,
	repo entities.Repository,
	allowMajorUpdates bool,
) *imagePlanner {
	return &imagePlanner{
		client:     client,
		rules:      rules,
		repo:       repo,
		allowMajor: allowMajorUpdates,
		listings:   make(map[registryLookup]registryListing),
	}
}

// choose returns the tag dep moves to -- "" when it stays -- and the newer tags it was not
// moved to, at most one per reason, each the newest of its kind.
//
// A pin a marker holds -- `autoupdate:hold` on its line -- stays where it is, and its newest
// candidate is reported without asking a registry anything. Otherwise the candidates are
// walked newest first. A tag a registry lacks is passed over for the next one, so a release
// whose image is missing does not hold back the release before it; with majors refused, by
// the run or by `autoupdate:hold-major` on the pin's line, a tag on a newer major is passed
// over the same way, so the pin still moves within its own major. A registry that cannot be
// asked ends the walk: no older tag could be verified either.
func (p *imagePlanner) choose(
	ctx context.Context, dep entities.Dependency, marker pinHold, released []string,
) (string, []heldUpgrade) {
	candidates := imageCandidates(dep.CurrentVer, released)
	if marker == holdAll {
		if len(candidates) == 0 {
			return "", nil
		}
		return "", []heldUpgrade{{dep: dep, candidate: candidates[0], reason: heldByComment, registry: ""}}
	}

	registries := entities.ImageRegistriesFor(p.rules, p.repo, dep.FilePath)
	allowMajor := p.allowMajor && marker != holdMajor

	var held []heldUpgrade
	reported := make(map[heldReason]bool)
	hold := func(candidate string, reason heldReason, registry string) {
		if reported[reason] {
			return
		}
		reported[reason] = true
		held = append(held, heldUpgrade{dep: dep, candidate: candidate, reason: reason, registry: registry})
	}

	for _, candidate := range candidates {
		if !allowMajor && !support.SameMajor(dep.CurrentVer, candidate) {
			// The marker is the reason given even when the run refuses majors as well: one
			// row, naming what holds the pin whatever the run's settings.
			reason := heldMajor
			if marker == holdMajor {
				reason = heldOnMajorByComment
			}
			hold(candidate, reason, "")
			continue
		}

		verdict := p.verify(ctx, registries, dep.Source, candidate)
		if verdict.err != nil {
			hold(candidate, heldUnverified, verdict.registry)
			logger.Warnf("[terraform] %s/%s: could not ask %s for the tags of %s: %v",
				p.repo.Organization, p.repo.Name, verdict.registry, dep.Source, verdict.err)
			return "", held
		}
		if !verdict.holds {
			hold(candidate, heldNotInRegistry, verdict.registry)
			continue
		}
		return candidate, held
	}

	return "", held
}

// registryVerdict is what the registries a file pulls from answered for one tag: whether all
// of them hold it, and otherwise the one that does not, or that could not be asked.
type registryVerdict struct {
	holds    bool
	registry string
	err      error
}

// verify asks every registry a file pulls from whether it holds image at tag.
func (p *imagePlanner) verify(
	ctx context.Context, registries []entities.ImageRegistryRule, image, tag string,
) registryVerdict {
	for _, rule := range registries {
		listing := p.listing(ctx, rule.Registry, rule.ImageRepository(image))
		if listing.err != nil {
			return registryVerdict{holds: false, registry: rule.Registry, err: listing.err}
		}
		if _, ok := listing.tags[tag]; !ok {
			return registryVerdict{holds: false, registry: rule.Registry, err: nil}
		}
	}
	return registryVerdict{holds: true, registry: "", err: nil}
}

// listing asks a registry for an image's tags, once per scan.
func (p *imagePlanner) listing(ctx context.Context, registry, repository string) registryListing {
	key := registryLookup{registry: strings.ToLower(registry), repository: repository}
	if cached, ok := p.listings[key]; ok {
		return cached
	}

	listing := registryListing{tags: nil, err: errNoRegistryClient}
	if p.client != nil {
		tags, err := p.client.ListTags(ctx, registry, repository)
		listing = registryListing{tags: make(map[string]struct{}, len(tags)), err: err}
		for _, tag := range tags {
			listing.tags[tag] = struct{}{}
		}
	}

	p.listings[key] = listing
	return listing
}

// imageCandidates returns the tags an image pin may move to, newest first: plain dotted
// versions strictly newer than the pin. When the pin is not a plain dotted version itself,
// nothing is.
//
// The tags are ordered here rather than trusted in the order they arrive: a provider sorts a
// list mixing `0.1.10` with `0.14.0.3` as strings once one of them is not semver, and the
// order is what decides which tag is offered first.
func imageCandidates(current string, tags []string) []string {
	if !plainVersionPattern.MatchString(current) {
		return nil
	}

	var candidates []string
	for _, tag := range tags {
		if plainVersionPattern.MatchString(tag) && support.IsNewerVersion(current, tag) {
			candidates = append(candidates, tag)
		}
	}

	slices.SortStableFunc(candidates, func(a, b string) int {
		switch {
		case support.IsNewerVersion(b, a):
			return -1
		case support.IsNewerVersion(a, b):
			return 1
		}
		return 0
	})
	return candidates
}

// logHeldUpgrades reports every newer tag an image pin was not moved to.
func logHeldUpgrades(repo entities.Repository, held []heldUpgrade) {
	for _, h := range held {
		logger.Warnf("[terraform] %s/%s: left %s at %s in %s although %s is newer: %s",
			repo.Organization, repo.Name, h.dep.Source, h.dep.CurrentVer, h.dep.FilePath,
			h.candidate, strings.ReplaceAll(h.describe(), "`", ""))
	}
}

// heldUpgradesSection renders the newer image tags this pull request does not apply and the
// chart pins it leaves where they are, or "" when there are none.
func heldUpgradesSection(held []heldUpgrade, heldCharts []heldChart) string {
	if len(held) == 0 && len(heldCharts) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("\n### Not applied\n\n")
	if len(held) > 0 {
		sb.WriteString("These image pins have a newer tag that this pull request leaves out:\n\n")
		sb.WriteString("| Image | File | In use | Newer tag | Why |\n")
		sb.WriteString("|-------|------|--------|-----------|-----|\n")
		for _, h := range held {
			fmt.Fprintf(&sb, "| `%s` | %s | `%s` | `%s` | %s |\n",
				h.dep.Source, h.dep.FilePath, h.dep.CurrentVer, h.candidate, h.describe())
		}
	}
	if len(held) > 0 && len(heldCharts) > 0 {
		sb.WriteString("\n")
	}
	sb.WriteString(heldChartsTable(heldCharts))
	return sb.String()
}
