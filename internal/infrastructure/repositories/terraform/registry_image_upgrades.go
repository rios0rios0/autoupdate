package terraform

import (
	"context"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/support/imagetag"
)

// registryImageUpgrade is what an upgrade of an image pinned by its full reference writes: the
// literal as it is, and as it becomes.
type registryImageUpgrade struct {
	pin *registryImagePin
	// digest is the digest written beside the new tag, "" when the pin carries none.
	digest string
}

// digestLookup identifies a digest in the planner's cache.
type digestLookup struct {
	registry   string
	repository string
	tag        string
}

// digestAnswer is what one registry answered for one tag's digest.
type digestAnswer struct {
	digest string
	err    error
}

// registryImagePlanner chooses the tag each image pinned by its full reference moves to.
//
// Such a pin is read from the registry that serves it, and only from there: its tags are the
// registry's, a pin becomes one only once the registry confirms it holds the tag the pin is
// on, and it moves to the newest tag the shared rule (imagetag) accepts -- the same suffix,
// the same number of version parts, and the same leading `v`. A registry that cannot be asked
// leaves the pin where it is, and so does a digest that cannot be resolved: a new tag is never
// written beside the previous tag's digest, nor without the digest the pin carried.
//
// The registries are asked anonymously. The repository being updated names the host, so the
// operator's registry credentials are never sent to it, as they are not for a chart
// repository either.
type registryImagePlanner struct {
	client     repositories.ImageManifestRepository
	mirrors    []entities.ImageMirrorRule
	repo       entities.Repository
	allowMajor bool
	listings   map[registryLookup]registryListing
	digests    map[digestLookup]digestAnswer
}

// newRegistryImagePlanner returns a planner for repo's image pins written in full.
func newRegistryImagePlanner(
	client repositories.ImageManifestRepository,
	opts entities.UpdateOptions,
	repo entities.Repository,
) *registryImagePlanner {
	return &registryImagePlanner{
		client:     client,
		mirrors:    opts.ImageMirrors,
		repo:       repo,
		allowMajor: opts.AllowMajorUpdates,
		listings:   make(map[registryLookup]registryListing),
		digests:    make(map[digestLookup]digestAnswer),
	}
}

// plan returns the upgrade of dc, nil when it stays, and the newer tags it was not moved to.
func (p *registryImagePlanner) plan(ctx context.Context, dc depWithContent) (*upgradeTask, []heldUpgrade) {
	pin := dc.Image
	if pin == nil {
		return nil, nil
	}
	dep := dc.Dependency
	registry, repository := upstreamOf(pin.ref, p.mirrors, p.repo, dep.FilePath)

	listing := p.listing(ctx, registry, repository)
	if listing.err != nil {
		logger.Infof("[terraform] %s:%d: could not ask %s for the tags of %s, leaving %s: %v",
			dep.FilePath, dep.Line, registry, repository, pin.written(), listing.err)
		return nil, nil
	}
	if _, confirmed := listing.tags[pin.ref.tag]; !confirmed {
		logger.Infof("[terraform] %s:%d: %s holds no tag %q for %s, so %s is not read as its pin; leaving it",
			dep.FilePath, dep.Line, registry, pin.ref.tag, repository, pin.written())
		return nil, nil
	}

	tags := make([]string, 0, len(listing.tags))
	for tag := range listing.tags {
		tags = append(tags, tag)
	}
	chosen, held := p.chooseTag(dep, pin, tags)
	if chosen == "" {
		return nil, held
	}

	digest := ""
	if pin.ref.digest != "" {
		answer := p.digest(ctx, registry, repository, chosen)
		if answer.err != nil {
			logger.Warnf("[terraform] %s:%d: could not resolve the digest of %s:%s on %s, leaving %s: %v",
				dep.FilePath, dep.Line, repository, chosen, registry, pin.written(), answer.err)
			return nil, append(held, heldUpgrade{dep: dep, candidate: chosen, reason: heldNoDigest, registry: registry})
		}
		digest = answer.digest
	}

	return &upgradeTask{
		dep:         dep,
		newVersion:  chosen,
		fileContent: dc.FileContent,
		kind:        depKindRegistryImage,
		chart:       nil,
		image:       &registryImageUpgrade{pin: pin, digest: digest},
	}, held
}

// chooseTag returns the tag a pin moves to among tags, "" when it stays, and the newer tag it
// was held from: by `autoupdate:hold`, by a refused major, or, for a tag pinned to its patch,
// by the minor the refused majors keep it on.
func (p *registryImagePlanner) chooseTag(
	dep entities.Dependency, pin *registryImagePin, tags []string,
) (string, []heldUpgrade) {
	newest := imagetag.BestUpgradeFor(pin.version, tags, true)
	if newest == "" {
		return "", nil
	}
	if pin.hold == holdAll {
		return "", []heldUpgrade{{dep: dep, candidate: newest, reason: heldByComment, registry: ""}}
	}
	if p.allowMajor && pin.hold != holdMajor {
		return newest, nil
	}

	chosen := imagetag.BestUpgradeFor(pin.version, tags, false)
	if chosen == newest {
		return chosen, nil
	}
	reason := heldMajor
	switch {
	case pin.version.SameMajor(newest):
		reason = heldMinor
	case pin.hold == holdMajor:
		reason = heldOnMajorByComment
	}
	return chosen, []heldUpgrade{{dep: dep, candidate: newest, reason: reason, registry: ""}}
}

// addRegistryImages plans the upgrades of the images deps pin by their full reference, and
// returns the other dependencies, in their order, for the rest of the plan.
func (plan *upgradePlan) addRegistryImages(
	ctx context.Context, planner *registryImagePlanner, deps []depWithContent,
) []depWithContent {
	others := make([]depWithContent, 0, len(deps))
	for _, dc := range deps {
		if dc.Kind != depKindRegistryImage {
			others = append(others, dc)
			continue
		}
		task, held := planner.plan(ctx, dc)
		plan.held = append(plan.held, held...)
		if task != nil {
			plan.upgrades = append(plan.upgrades, *task)
		}
	}
	return others
}

// listing asks a registry for an image's tags, once per scan.
func (p *registryImagePlanner) listing(ctx context.Context, registry, repository string) registryListing {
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

// digest asks a registry for the digest a tag resolves to, once per scan.
func (p *registryImagePlanner) digest(ctx context.Context, registry, repository, tag string) digestAnswer {
	key := digestLookup{registry: strings.ToLower(registry), repository: repository, tag: tag}
	if cached, ok := p.digests[key]; ok {
		return cached
	}

	answer := digestAnswer{digest: "", err: errNoRegistryClient}
	if p.client != nil {
		digest, err := p.client.ManifestDigest(ctx, registry, repository, tag)
		answer = digestAnswer{digest: digest, err: err}
	}

	p.digests[key] = answer
	return answer
}

// applyRegistryImageUpgrade rewrites the literal of an image pinned by its full reference:
// only the tag and the digest change, the name and everything around the literal stay as they
// are. The literal is found on its own line, at the column the scan read it, or as the only
// copy of it on that line when an earlier rewrite of the line moved it; anything else leaves
// the file as it is rather than rewrite a literal the scan did not read.
func applyRegistryImageUpgrade(content string, task upgradeTask) string {
	pin := task.image.pin
	old := `"` + pin.written() + `"`
	replacement := `"` + pin.rewritten(task.newVersion, task.image.digest) + `"`

	start, end, ok := lineBounds(content, task.dep.Line)
	if !ok {
		return leaveRegistryImage(content, task)
	}
	line := content[start:end]

	at := -1
	if column := pin.column - 1; column >= 0 && strings.HasPrefix(line[min(column, len(line)):], old) {
		at = column
	} else if strings.Count(line, old) == 1 {
		at = strings.Index(line, old)
	}
	if at < 0 {
		return leaveRegistryImage(content, task)
	}

	at += start
	return content[:at] + replacement + content[at+len(old):]
}

// leaveRegistryImage says that a pin is no longer where the scan read it, and leaves the file.
func leaveRegistryImage(content string, task upgradeTask) string {
	logger.Warnf("[terraform] %s:%d: %s is no longer where it was read, leaving it",
		task.dep.FilePath, task.dep.Line, task.image.pin.written())
	return content
}
