package terraform

import (
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/support/imagetag"
)

const (
	// dockerHub is the registry an image reference written without a host is pulled from.
	dockerHub = "docker.io"
	// dockerHubIndex is another name Docker Hub goes by in a reference.
	dockerHubIndex = "index.docker.io"
	// officialNamespace is where Docker Hub keeps the official images a reference names by a
	// single segment: `busybox` is `library/busybox`.
	officialNamespace = "library"
	// localhost is the one registry host written without a dot or a port.
	localhost = "localhost"
)

var (
	// pathComponentPattern is one component of a repository path, as the OCI Distribution
	// specification defines it.
	pathComponentPattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)

	// referenceHostPattern is a registry host, with an optional port.
	referenceHostPattern = regexp.MustCompile(
		`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*(?::[0-9]{1,5})?$`,
	)

	// referenceTagPattern is a tag, as the OCI Distribution specification defines it.
	referenceTagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

	// referenceDigestPattern is the only digest a pin is read with and written with.
	referenceDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

	// imageMarkerPattern is the comment that names the image a literal holding only a tag (and
	// its digest) belongs to: `# autoupdate:image ghcr.io/example/app`, after the literal on its
	// line. The name follows the comment's opening at once or after spaces.
	imageMarkerPattern = regexp.MustCompile(`(?:#|//|/\*)\s*autoupdate:image\s+([^\s*]+)`)

	// bareTagPattern is a literal holding only a tag, with an optional digest: the shape an image
	// marker applies to.
	bareTagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}(?:@sha256:[0-9a-f]{64})?$`)

	// letterPattern finds a letter: an image is named by words, so a name made of digits alone
	// -- the `11` of `"11:00"` -- names no image.
	letterPattern = regexp.MustCompile(`[a-z]`)
)

// floatingTags are the tags that name whatever was pushed last rather than a version. A pin on
// one of them has nothing to compare, and the scan says so.
//
//nolint:gochecknoglobals // read-only lookup table
var floatingTags = map[string]bool{
	"latest": true, "stable": true, "edge": true, "lts": true,
	"main": true, "master": true, "nightly": true, "dev": true,
}

// imageReference is a container image reference written in full in a string literal:
// `[host[:port]/]path[:tag][@sha256:<digest>]`.
type imageReference struct {
	// name is the image as written, host and any mirror prefix included.
	name string
	// host is the registry host the reference names, or "" when it names none.
	host string
	// path is the image's repository path below host, the whole name when there is no host.
	path string
	tag  string
	// digest is `sha256:<hex>`, or "" when the reference pins the tag alone.
	digest string
}

// registryImagePin is an image a string literal pins by its full reference, and where the
// literal is.
type registryImagePin struct {
	ref imageReference
	// version is the tag read as a version.
	version imagetag.Pinned
	// start is where the literal's text begins in its file, just after its quote, and column
	// where that is on its line.
	start  int
	column int
	// hold is what the hold markers after the literal on its line ask of it.
	hold pinHold
	// marked reports whether the literal holds only the tag and its digest, the image named by an
	// `autoupdate:image` marker after it.
	marked bool
}

// written returns the literal the pin is written as.
func (p *registryImagePin) written() string {
	return p.rewritten(p.ref.tag, p.ref.digest)
}

// rewritten returns the literal with tag and digest in place of the pin's own, everything else
// as written.
func (p *registryImagePin) rewritten(tag, digest string) string {
	literal := tag
	if !p.marked {
		literal = p.ref.name + ":" + tag
	}
	if digest != "" {
		literal += "@" + digest
	}
	return literal
}

// parseImageReference reads literal as an image reference. Nothing else is: a string with a
// space or a URL scheme, a path a registry cannot name, a tag or a digest that is not one, a
// digest written on its own. A
// reference without a host whose name is one segment holding a dot -- a service address such
// as `queue.messaging:9092` -- or no letter at all -- a time such as `11:00` -- is not read as
// an image either.
func parseImageReference(literal string) (imageReference, bool) {
	// A digest on its own -- `sha256:<hex>` -- reads like a name and a tag, and is neither.
	if referenceDigestPattern.MatchString(literal) {
		return imageReference{}, false
	}

	var ref imageReference
	rest := literal
	if before, digest, found := strings.Cut(rest, "@"); found {
		if !referenceDigestPattern.MatchString(digest) {
			return imageReference{}, false
		}
		rest, ref.digest = before, digest
	}

	if colon := strings.LastIndexByte(rest, ':'); colon > strings.LastIndexByte(rest, '/') {
		ref.tag = rest[colon+1:]
		rest = rest[:colon]
		if !referenceTagPattern.MatchString(ref.tag) {
			return imageReference{}, false
		}
	}
	ref.name = rest

	host, repoPath, ok := splitImageName(rest)
	if !ok {
		return imageReference{}, false
	}
	ref.host, ref.path = host, repoPath
	return ref, true
}

// splitImageName splits an image name, without its tag or digest, into the registry host it
// names ("" when none) and its repository path, and reports whether it names an image at all:
// every segment must be one a registry can name, and a name without a host whose one segment
// holds a dot -- a service address -- or whose last segment has no letter -- a time -- does not.
func splitImageName(name string) (string, string, bool) {
	host := ""
	segments := strings.Split(name, "/")
	if len(segments) > 1 && isRegistryHost(segments[0]) {
		if !referenceHostPattern.MatchString(segments[0]) {
			return "", "", false
		}
		host = segments[0]
		segments = segments[1:]
	}
	for _, segment := range segments {
		if !pathComponentPattern.MatchString(segment) {
			return "", "", false
		}
	}

	last := segments[len(segments)-1]
	if !letterPattern.MatchString(last) || (host == "" && len(segments) == 1 && strings.Contains(last, ".")) {
		return "", "", false
	}
	return host, strings.Join(segments, "/"), true
}

// isRegistryHost reports whether the first segment of a reference names a registry: the
// Docker rule, under which it does when it holds a dot or a port, or is `localhost`.
func isRegistryHost(segment string) bool {
	return strings.ContainsAny(segment, ".:") || segment == localhost
}

// scanRegistryImagePins returns the images the string literals of a .tf or .hcl file pin by
// their full reference, with a tag that reads as a version: `quay.io/brancz/kube-rbac-proxy:
// v0.15.0`, `busybox:1.34`, `ghcr.io/example/app:1.2.3@sha256:...`. Any attribute counts --
// a variable's default, a local, a Terragrunt input, a `set` block's value, an object's
// attribute -- while an object's keys never do. A literal claimed is left to the scan that
// claimed it, and a file that deploys nothing (deploysImagePins), or does not parse, has none.
//
// A reference pinned by digest alone has no tag to compare, and one on a tag that is not a
// version has nothing to compare it with: both are logged and left alone.
func scanRegistryImagePins(content, filePath string, claimed map[int]bool) []depWithContent {
	if !deploysImagePins(filePath) || !strings.Contains(content, ":") {
		return nil
	}

	file, diags := hclsyntax.ParseConfig([]byte(content), filePath, hcl.InitialPos)
	if diags.HasErrors() || file == nil {
		logger.Debugf("[terraform] %s: not reading its image references, it does not parse: %v", filePath, diags)
		return nil
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		return nil
	}

	var deps []depWithContent
	for _, literal := range stringLiterals(body, content) {
		if claimed[literal.start] {
			continue
		}
		if dep, found := registryImageDependency(content, filePath, literal); found {
			deps = append(deps, dep)
		}
	}
	return deps
}

// stringLiterals returns every string literal of body written without interpolation or escape
// sequences, in the order they appear, leaving out the keys of objects.
func stringLiterals(body *hclsyntax.Body, content string) []literalString {
	keys := make(map[hcl.Range]bool)
	var literals []literalString
	_ = hclsyntax.VisitAll(body, func(node hclsyntax.Node) hcl.Diagnostics {
		switch expr := node.(type) {
		case *hclsyntax.ObjectConsKeyExpr:
			keys[expr.Wrapped.Range()] = true
		case *hclsyntax.TemplateExpr:
			if keys[expr.Range()] {
				return nil
			}
			file := &terraformFile{path: "", content: content, body: nil}
			if literal, ok := stringLiteral(file, expr); ok {
				literals = append(literals, literal)
			}
		}
		return nil
	})
	return literals
}

// registryImageDependency reads one literal as an image pin: a reference written in full, or a
// tag an `autoupdate:image` marker names the image of.
func registryImageDependency(content, filePath string, literal literalString) (depWithContent, bool) {
	ref, marked, ok := markedImageReference(content, filePath, literal)
	if !ok {
		ref, ok = parseImageReference(literal.value)
	}
	if !ok || (ref.tag == "" && ref.digest == "") {
		return depWithContent{}, false
	}
	if ref.tag == "" {
		logger.Infof("[terraform] %s:%d: %s is pinned by digest alone, with no tag to compare; leaving it",
			filePath, literal.line, ref.name)
		return depWithContent{}, false
	}

	version, versioned := imagetag.ParsePinned(ref.tag)
	if !versioned {
		logNotVersioned(filePath, literal.line, ref)
		return depWithContent{}, false
	}

	lineStart := strings.LastIndexByte(content[:literal.start], '\n') + 1
	pin := &registryImagePin{
		ref:     ref,
		version: version,
		start:   literal.start,
		column:  literal.start - lineStart,
		hold:    holdOn(content, literal.end),
		marked:  marked,
	}
	return depWithContent{
		Dependency: entities.Dependency{
			Name:       ref.name,
			Source:     ref.name,
			CurrentVer: ref.tag,
			LatestVer:  "",
			FilePath:   filePath,
			Line:       literal.line,
		},
		FileContent: content,
		Kind:        depKindRegistryImage,
		Chart:       nil,
		Hold:        pin.hold,
		Image:       pin,
	}, true
}

// markedImageReference reads a literal holding only a tag, and its digest, as the image an
// `autoupdate:image` marker after it on its line names. The marker belongs to the literal just
// before it: one with another string between them names another literal's image. A marker
// whose name is not an image name, or that carries a tag or a digest of its own, is logged and
// read as naming nothing.
func markedImageReference(content, filePath string, literal literalString) (imageReference, bool, bool) {
	if !bareTagPattern.MatchString(literal.value) || literal.end < 0 || literal.end > len(content) {
		return imageReference{}, false, false
	}
	// The literal's closing quote is not between it and its marker.
	rest := strings.TrimPrefix(content[literal.end:], `"`)
	if newline := strings.IndexByte(rest, '\n'); newline >= 0 {
		rest = rest[:newline]
	}
	match := imageMarkerPattern.FindStringSubmatchIndex(rest)
	if match == nil || strings.Contains(rest[:match[0]], `"`) {
		return imageReference{}, false, false
	}

	marker := rest[match[2]:match[3]]
	named, ok := parseImageReference(marker)
	if !ok || named.tag != "" || named.digest != "" {
		logger.Warnf("[terraform] %s:%d: the marker `autoupdate:image %s` does not name an image without a "+
			"tag or a digest; leaving %q", filePath, literal.line, marker, literal.value)
		return imageReference{}, false, false
	}

	named.tag, named.digest, _ = strings.Cut(literal.value, "@")
	return named, true, true
}

// logNotVersioned says that a reference's tag is not a version. A floating tag, or the tag of
// a name with a path, is an image the reader would expect to be looked at; anything else --
// `s3:GetObject`, `mtls:any` -- is most likely no image at all, and only said at debug level.
func logNotVersioned(filePath string, line int, ref imageReference) {
	if floatingTags[strings.ToLower(ref.tag)] || strings.Contains(ref.name, "/") {
		logger.Infof(
			"[terraform] %s:%d: the tag %q of %s is not a version; leaving it",
			filePath,
			line,
			ref.tag,
			ref.name,
		)
		return
	}
	logger.Debugf("[terraform] %s:%d: %q does not pin a versioned image", filePath, line, ref.name+":"+ref.tag)
}

// claimedImageLiterals returns where the literals the organization's own image pins
// (imagePinPattern) are written in an .hcl file begin, just after their quote: those are read
// as an organization's own images, and never looked up on Docker Hub as well.
func claimedImageLiterals(content string) map[int]bool {
	claimed := make(map[int]bool)
	for _, match := range imagePinPattern.FindAllStringSubmatchIndex(content, -1) {
		claimed[match[4]] = true
	}
	return claimed
}

// upstreamOf returns the registry ref is pulled from and its repository there: the registry a
// mirror rule covering the file names for the reference's prefix, else the host it names, else
// Docker Hub, whose official images a one-segment name stands for.
func upstreamOf(
	ref imageReference, mirrors []entities.ImageMirrorRule, repo entities.Repository, filePath string,
) (string, string) {
	registry, repository := ref.host, ref.path
	if rule, upstream, mirrored := entities.ImageMirrorFor(mirrors, repo, filePath, ref.name); mirrored {
		registry, repository = rule.Registry, upstream
	}
	if registry == "" {
		registry = dockerHub
	}
	if isDockerHub(registry) && !strings.Contains(repository, "/") {
		repository = officialNamespace + "/" + repository
	}
	return registry, repository
}

// isDockerHub reports whether registry names Docker Hub.
func isDockerHub(registry string) bool {
	lowered := strings.ToLower(registry)
	return lowered == dockerHub || lowered == dockerHubIndex
}
