package dockerfile

import (
	"context"
	"errors"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

const (
	// dockerHubRegistry is how a reference names Docker Hub, and the registry a name without a
	// host is read from.
	dockerHubRegistry = "docker.io"
	// dockerHubIndex is Docker Hub's other name in a reference.
	dockerHubIndex = "index.docker.io"
	// officialNamespace holds Docker Hub's official images, which a reference names alone.
	officialNamespace = "library"
	// sha256Prefix starts every digest this updater writes or refreshes.
	sha256Prefix = "sha256:"
)

// errNoImageRegistry is what a digest lookup answers when no registry client is wired.
var errNoImageRegistry = errors.New("no registry client to resolve the digest with")

// imageSource is the registry and repository a FROM clause's tags and digests are read from:
// the clause's own, or the registry an image_mirrors prefix stands for.
type imageSource struct {
	registry   string
	repository string
}

// dockerHub reports whether the source is Docker Hub, read through its own tag API.
func (s imageSource) dockerHub() bool {
	return s.registry == dockerHubRegistry || s.registry == dockerHubIndex
}

// String names the source in a log line.
func (s imageSource) String() string {
	return s.registry + "/" + s.repository
}

// digestKey identifies a digest in the planner's cache.
type digestKey struct {
	source imageSource
	tag    string
}

// digestAnswer is what the registry answered for one tag's digest.
type digestAnswer struct {
	digest string
	err    error
}

// imagePlanner chooses what each FROM clause moves to: a newer tag, with the digest that tag
// resolves to when the clause pins one, or, for a digest-pinned clause with no newer tag, the
// digest its unchanged tag resolves to today.
//
// A clause on Docker Hub is read through Docker Hub's tag API, which reports each tag's digest
// in the listing. A clause on any other registry is read through the registry API, anonymously:
// the repository being updated names the host, so the operator's registry credentials are
// never sent to it. Every answer is cached for the run of one repository.
type imagePlanner struct {
	images     repositories.ImageManifestRepository
	mirrors    []entities.ImageMirrorRule
	repo       entities.Repository
	allowMajor bool
	listings   map[imageSource]*tagIndex
	digests    map[digestKey]digestAnswer
}

// newImagePlanner returns a planner for the FROM clauses of repo.
func newImagePlanner(
	images repositories.ImageManifestRepository, opts entities.UpdateOptions, repo entities.Repository,
) *imagePlanner {
	return &imagePlanner{
		images:     images,
		mirrors:    opts.ImageMirrors,
		repo:       repo,
		allowMajor: opts.AllowMajorUpdates,
		listings:   make(map[imageSource]*tagIndex),
		digests:    make(map[digestKey]digestAnswer),
	}
}

// determine returns the upgrades of refs, in their order.
func (p *imagePlanner) determine(ctx context.Context, refs []imageRef) []upgradeTask {
	var upgrades []upgradeTask
	for _, ref := range refs {
		source := p.sourceOf(ref)

		var index *tagIndex
		if ref.parsed.Version != "" || source.dockerHub() {
			var ok bool
			if index, ok = p.listing(ctx, source); !ok {
				continue
			}
		}

		task, decided := p.upgrade(ctx, ref, source, index)
		if !decided {
			task, decided = p.refresh(ctx, ref, source, index)
		}
		if decided && task != nil {
			upgrades = append(upgrades, *task)
		}
	}
	return upgrades
}

// sourceOf returns where a clause's tags are read: the registry an image_mirrors prefix of its
// name stands for, otherwise its own host, Docker Hub when it names none.
func (p *imagePlanner) sourceOf(ref imageRef) imageSource {
	registry := ref.parsed.Registry
	repository := ref.parsed.Namespace + "/" + ref.parsed.Image
	if ref.parsed.Namespace == "" {
		repository = ref.parsed.Image
	}

	if rule, upstream, ok := entities.ImageMirrorFor(p.mirrors, p.repo, ref.dep.FilePath, ref.dep.Source); ok {
		registry, repository = rule.Registry, upstream
	}
	if registry == "" {
		registry = dockerHubRegistry
	}

	source := imageSource{registry: strings.ToLower(registry), repository: repository}
	if source.dockerHub() && !strings.Contains(repository, "/") {
		source.repository = officialNamespace + "/" + repository
	}
	return source
}

// listing reads a source's tags once per run, and reports whether it could.
func (p *imagePlanner) listing(ctx context.Context, source imageSource) (*tagIndex, bool) {
	if index, cached := p.listings[source]; cached {
		return index, index != nil
	}

	tags, err := p.fetchListing(ctx, source)
	if err != nil {
		logger.Warnf("[dockerfile] Failed to fetch tags for %s: %v", source, err)
		p.listings[source] = nil
		return nil, false
	}

	index := newTagIndex(tags)
	p.listings[source] = index
	return index, true
}

// fetchListing asks Docker Hub's tag API, or another registry's registry API.
func (p *imagePlanner) fetchListing(ctx context.Context, source imageSource) ([]registryTag, error) {
	if source.dockerHub() {
		namespace, image, _ := strings.Cut(source.repository, "/")
		if namespace == officialNamespace {
			namespace = ""
		}
		return fetchTagsFunc(ctx, &parsedImageRef{Namespace: namespace, Image: image})
	}

	if p.images == nil {
		return nil, errNoImageRegistry
	}
	names, err := p.images.ListTags(ctx, source.registry, source.repository)
	if err != nil {
		return nil, err
	}
	tags := make([]registryTag, 0, len(names))
	for _, name := range names {
		tags = append(tags, registryTag{Name: name, Digest: ""})
	}
	return tags, nil
}

// digest returns the digest tag resolves to: from the listing when it reports one, otherwise
// asked of the registry, once per run.
func (p *imagePlanner) digest(ctx context.Context, source imageSource, index *tagIndex, tag string) digestAnswer {
	if index != nil {
		if digest, found := index.digests[tag]; found {
			return digestAnswer{digest: digest, err: nil}
		}
	}

	key := digestKey{source: source, tag: tag}
	if cached, ok := p.digests[key]; ok {
		return cached
	}

	answer := digestAnswer{digest: "", err: errNoImageRegistry}
	if p.images != nil {
		digest, err := p.images.ManifestDigest(ctx, source.registry, source.repository, tag)
		answer = digestAnswer{digest: digest, err: err}
	}
	p.digests[key] = answer
	return answer
}

// upgrade returns the move of ref to a newer tag. It reports the clause decided when a newer
// tag exists, even when the move is refused because its digest cannot be resolved: a clause is
// then left as it is rather than given a refreshed digest beside a tag that is behind.
func (p *imagePlanner) upgrade(
	ctx context.Context, ref imageRef, source imageSource, index *tagIndex,
) (*upgradeTask, bool) {
	if ref.parsed.Version == "" || index == nil {
		return nil, false
	}

	newTag := findBestUpgrade(ref.parsed, index.names, p.allowMajor)
	if newTag == "" || newTag == ref.parsed.Tag {
		return nil, false
	}

	task := upgradeTask{dep: ref.dep, newTag: newTag, parsed: ref.parsed, newDigest: ""}
	if ref.parsed.Digest == "" {
		return &task, true
	}

	answer := p.digest(ctx, source, index, newTag)
	if answer.err != nil {
		logger.Warnf(
			"[dockerfile] %s: could not resolve the digest of %s:%s on %s (%v); "+
				"leaving the digest-pinned base image unchanged",
			ref.dep.FilePath, source.repository, newTag, source.registry, answer.err,
		)
		return nil, true
	}
	task.newDigest = answer.digest
	return &task, true
}

// refresh returns the move of a digest-pinned clause to the digest its unchanged tag resolves
// to today, when that differs from the one it pins. Only a SHA-256 pin is refreshed: that is
// the only digest a registry is asked for.
func (p *imagePlanner) refresh(
	ctx context.Context, ref imageRef, source imageSource, index *tagIndex,
) (*upgradeTask, bool) {
	pinned := ref.parsed.Digest
	if !strings.HasPrefix(pinned, sha256Prefix) {
		return nil, false
	}

	answer := p.digest(ctx, source, index, ref.parsed.Tag)
	if answer.err != nil {
		logger.Infof("[dockerfile] %s: could not resolve the digest of %s:%s on %s, leaving it: %v",
			ref.dep.FilePath, source.repository, ref.parsed.Tag, source.registry, answer.err)
		return nil, true
	}
	if strings.EqualFold(answer.digest, pinned) {
		return nil, true
	}

	return &upgradeTask{dep: ref.dep, newTag: ref.parsed.Tag, parsed: ref.parsed, newDigest: answer.digest}, true
}
