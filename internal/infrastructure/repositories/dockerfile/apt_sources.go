package dockerfile

import (
	"regexp"
	"slices"
	"strings"
)

const (
	// archSentinel stands for `$(dpkg --print-architecture)` in a source line
	// until the line is read, where it means "every architecture of the build".
	archSentinel = "\x00arch\x00"

	archAMD64 = "amd64"
	archARM64 = "arm64"

	distroDebian = "debian"
	distroUbuntu = "ubuntu"

	httpsScheme = "https://"
)

// defaultBuildArchitectures are the architectures a pin must be published for
// when the Dockerfile names none: a FROM without a literal `--platform` may be
// built for either, so a version qualifies only if both have it.
func defaultBuildArchitectures() []string { return []string{archAMD64, archARM64} }

// aptIndexLocation is one suite of one repository and the components read
// from it.
type aptIndexLocation struct {
	uri        string
	suite      string
	components []string
}

// aptSourceGroup is one source a package can come from: a `deb` line the
// Dockerfile writes, or the base distribution's own archive, which spans
// several suites and, for Ubuntu, a different host per architecture.
type aptSourceGroup struct {
	label string
	// locations holds the suites read for each architecture; the "" key
	// applies to every architecture.
	locations map[string][]aptIndexLocation
	// archs is the literal `arch=` list of a `deb` line, nil when the source
	// serves the build's architectures.
	archs []string
	// base marks the base distribution's archive.
	base bool
}

// locationsFor returns the suites read for one architecture.
func (g *aptSourceGroup) locationsFor(arch string) []aptIndexLocation {
	if locations, found := g.locations[arch]; found {
		return locations
	}
	return g.locations[""]
}

// baseDistro is a base image whose distribution release is certain.
type baseDistro struct {
	name     string
	codename string
}

// distroCodenames maps the version numbers the official images are tagged with
// to their release codenames. Only releases whose archive layout this package
// knows are listed: a tag outside them is not a certain base.
//
//nolint:gochecknoglobals // read-only lookup table
var distroCodenames = map[string]map[string]string{
	distroDebian: {"11": "bullseye", "12": "bookworm", "13": "trixie"},
	distroUbuntu: {"20.04": "focal", "22.04": "jammy", "24.04": "noble"},
}

// distroVersionPattern reads the release a tag names: a codename or a version
// number, before any variant or date suffix.
var distroVersionPattern = regexp.MustCompile(`^([a-z]+|\d+(?:\.\d+)?)(?:[.-]|$)`)

// baseDistroOf reads the distribution release of an official `debian` or
// `ubuntu` base image from its tag, reporting false for any other image or for
// a tag that does not name one release, such as `stable` or `latest`.
func baseDistroOf(image string) (*baseDistro, bool) {
	reference, _, _ := strings.Cut(image, "@")
	slash := strings.LastIndex(reference, "/")
	colon := strings.LastIndex(reference, ":")
	if colon <= slash {
		return nil, false
	}
	name, tag := strings.ToLower(reference[:colon]), reference[colon+1:]
	name = strings.TrimPrefix(strings.TrimPrefix(name, "docker.io/"), "library/")

	codenames, known := distroCodenames[name]
	if !known || strings.Contains(tag, "backports") {
		return nil, false
	}

	match := distroVersionPattern.FindStringSubmatch(tag)
	if match == nil {
		return nil, false
	}
	release := match[1]
	if name == distroDebian {
		release, _, _ = strings.Cut(release, ".")
	}
	for number, codename := range codenames {
		if release == number || release == codename {
			return &baseDistro{name: name, codename: codename}, true
		}
	}
	return nil, false
}

// distroArchive is the source group of a base distribution's own archive:
// the release, its updates and its security suite, as the official images
// configure them.
func distroArchive(distro *baseDistro) *aptSourceGroup {
	codename := distro.codename
	if distro.name == distroDebian {
		components := []string{"main"}
		return &aptSourceGroup{
			label: "the " + codename + " Debian archive",
			base:  true,
			locations: map[string][]aptIndexLocation{"": {
				{uri: "https://deb.debian.org/debian", suite: codename, components: components},
				{uri: "https://deb.debian.org/debian", suite: codename + "-updates", components: components},
				{uri: "https://deb.debian.org/debian-security", suite: codename + "-security", components: components},
			}},
		}
	}

	components := []string{"main", "restricted", "universe", "multiverse"}
	ubuntuSuites := func(uri, securityURI string) []aptIndexLocation {
		return []aptIndexLocation{
			{uri: uri, suite: codename, components: components},
			{uri: uri, suite: codename + "-updates", components: components},
			{uri: securityURI, suite: codename + "-security", components: components},
		}
	}
	ports := ubuntuSuites("https://ports.ubuntu.com/ubuntu-ports", "https://ports.ubuntu.com/ubuntu-ports")
	return &aptSourceGroup{
		label: "the " + codename + " Ubuntu archive",
		base:  true,
		locations: map[string][]aptIndexLocation{
			"":        ports,
			archAMD64: ubuntuSuites("https://archive.ubuntu.com/ubuntu", "https://security.ubuntu.com/ubuntu"),
			"i386":    ubuntuSuites("https://archive.ubuntu.com/ubuntu", "https://security.ubuntu.com/ubuntu"),
		},
	}
}

// platformArchitectures reads the architecture of a literal `--platform`
// value, reporting false for anything else.
func platformArchitectures(platform string) ([]string, bool) {
	architectures := map[string]string{
		"linux/amd64": archAMD64, "linux/arm64": archARM64, "linux/arm64/v8": archARM64,
		"linux/arm/v7": "armhf", "linux/386": "i386", "linux/ppc64le": "ppc64el", "linux/s390x": "s390x",
	}
	if arch, found := architectures[strings.ToLower(platform)]; found {
		return []string{arch}, true
	}
	return nil, false
}

// stageResolver resolves the command substitutions whose value is certain in a
// stage: the architecture, which stands for every architecture of the build,
// and the release codename, which only a certain base image fixes.
func stageResolver(distro *baseDistro) substitutionResolver {
	return func(command string) (string, bool) {
		switch normalizeCommand(command) {
		case "dpkg --print-architecture":
			return archSentinel, true
		case "lsb_release -cs", "lsb_release -sc",
			". /etc/os-release && echo $VERSION_CODENAME", ". /etc/os-release; echo $VERSION_CODENAME":
			if distro == nil {
				return "", false
			}
			return distro.codename, true
		default:
			return "", false
		}
	}
}

// normalizeCommand drops quotes and braces and collapses blanks, so that the
// spellings of one well-known command compare equal.
func normalizeCommand(command string) string {
	cleaned := strings.NewReplacer(`"`, "", `'`, "", "{", "", "}", "").Replace(command)
	return strings.Join(strings.Fields(cleaned), " ")
}

// parseSourceContent reads the text a Dockerfile writes into an apt source
// file: one-line `deb` entries, or deb822 paragraphs. It returns the reason the
// text cannot be read with certainty, if any.
func parseSourceContent(text string) ([]*aptSourceGroup, string) {
	if strings.Contains(text, "Types:") || strings.Contains(text, "URIs:") {
		return parseDeb822Sources(text)
	}

	var groups []*aptSourceGroup
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "deb-src") {
			continue
		}
		group, reason := parseDebLine(line)
		if reason != "" {
			return nil, reason
		}
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		return nil, "the source text holds no `deb` entry"
	}
	return groups, ""
}

// parseDebLine reads one `deb [options] uri suite components...` entry.
func parseDebLine(line string) (*aptSourceGroup, string) {
	fields := strings.Fields(line)
	if len(fields) == 0 || fields[0] != "deb" {
		return nil, "a source line is not a `deb` entry: " + printable(line)
	}
	fields = fields[1:]

	var options []string
	if len(fields) > 0 && strings.HasPrefix(fields[0], "[") {
		closing := -1
		for index, field := range fields {
			if strings.HasSuffix(field, "]") {
				closing = index
				break
			}
		}
		if closing < 0 {
			return nil, "a source line's options are not closed: " + printable(line)
		}
		joined := strings.Join(fields[:closing+1], " ")
		options = strings.Fields(strings.TrimSuffix(strings.TrimPrefix(joined, "["), "]"))
		fields = fields[closing+1:]
	}

	archs, reason := sourceArchitectures(options)
	if reason != "" {
		return nil, reason
	}
	if len(fields) < 3 { //nolint:mnd // uri, suite and at least one component
		return nil, "a source line names no component: " + printable(line)
	}
	return newSourceGroup([]string{fields[0]}, []string{fields[1]}, fields[2:], archs)
}

// sourceArchitectures reads the `arch=` option of a source entry.
func sourceArchitectures(options []string) ([]string, string) {
	for _, option := range options {
		key, value, _ := strings.Cut(option, "=")
		switch key {
		case "arch":
			if value == archSentinel {
				return nil, ""
			}
			if strings.Contains(value, archSentinel) {
				return nil, "a source line mixes the build architecture with literal ones"
			}
			return strings.Split(value, ","), ""
		case "arch+", "arch-":
			return nil, "a source line adjusts the architecture list"
		}
	}
	return nil, ""
}

// newSourceGroup builds the group of one entry, checking that every part of it
// is literal and readable over HTTPS.
func newSourceGroup(uris, suites, components, archs []string) (*aptSourceGroup, string) {
	locations := make([]aptIndexLocation, 0, len(uris)*len(suites))
	for _, uri := range uris {
		httpsURI, reason := sourceURI(uri)
		if reason != "" {
			return nil, reason
		}
		for _, suite := range suites {
			if strings.HasSuffix(suite, "/") || strings.Contains(suite, archSentinel) {
				return nil, "a source names a flat repository or an unknown suite: " + printable(suite)
			}
			locations = append(locations, aptIndexLocation{uri: httpsURI, suite: suite, components: components})
		}
	}
	for _, component := range components {
		if strings.Contains(component, archSentinel) {
			return nil, "a source component is not literal"
		}
	}

	label := strings.TrimSuffix(locations[0].uri, "/") + " " + locations[0].suite
	return &aptSourceGroup{label: label, archs: archs, locations: map[string][]aptIndexLocation{"": locations}}, ""
}

// sourceURI returns the HTTPS address the indexes of a repository are read
// from. A plain `http://` repository is read over HTTPS from the same host.
func sourceURI(uri string) (string, string) {
	switch {
	case strings.Contains(uri, archSentinel):
		return "", "a source address is not literal"
	case strings.HasPrefix(uri, httpsScheme):
		return strings.TrimSuffix(uri, "/"), ""
	case strings.HasPrefix(uri, "http://"):
		return httpsScheme + strings.TrimSuffix(strings.TrimPrefix(uri, "http://"), "/"), ""
	default:
		return "", "a source is not an HTTP repository: " + printable(uri)
	}
}

// parseDeb822Sources reads deb822 `.sources` paragraphs.
func parseDeb822Sources(text string) ([]*aptSourceGroup, string) {
	var groups []*aptSourceGroup
	for paragraph := range strings.SplitSeq(strings.ReplaceAll(text, "\r", ""), "\n\n") {
		fields, reason := deb822Fields(paragraph)
		if reason != "" {
			return nil, reason
		}
		if len(fields) == 0 || strings.EqualFold(fields["enabled"], "no") ||
			!containsField(fields["types"], "deb") {
			continue
		}

		archs := strings.Fields(fields["architectures"])
		if len(archs) == 1 && archs[0] == archSentinel {
			archs = nil
		}
		group, reason := newSourceGroup(
			strings.Fields(fields["uris"]), strings.Fields(fields["suites"]),
			strings.Fields(fields["components"]), archs,
		)
		if reason != "" {
			return nil, reason
		}
		if len(strings.Fields(fields["components"])) == 0 {
			return nil, "a deb822 source names no component"
		}
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		return nil, "the source text holds no enabled `deb` entry"
	}
	return groups, ""
}

// deb822Fields reads one paragraph's fields, keyed in lower case. A field
// continued on further lines is read only for `Signed-By`, whose value is not
// needed.
func deb822Fields(paragraph string) (map[string]string, string) {
	fields := map[string]string{}
	previous := ""
	for line := range strings.SplitSeq(paragraph, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if previous != "signed-by" {
				return nil, "a deb822 field other than Signed-By spans several lines"
			}
			continue
		}
		key, value, found := strings.Cut(line, ":")
		if !found {
			return nil, "a deb822 line is not a field: " + printable(line)
		}
		previous = strings.ToLower(strings.TrimSpace(key))
		fields[previous] = strings.TrimSpace(value)
	}
	return fields, ""
}

func containsField(list, value string) bool {
	return slices.Contains(strings.Fields(list), value)
}

// printable renders source text for a log line, with the architecture
// placeholder spelled the way the Dockerfile wrote it.
func printable(text string) string {
	return strings.ReplaceAll(text, archSentinel, "$(dpkg --print-architecture)")
}
