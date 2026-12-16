package terraform

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	logger "github.com/sirupsen/logrus"
	"github.com/zclconf/go-cty/cty"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

const (
	// helmReleaseResource is the Helm provider's resource that installs a chart.
	helmReleaseResource = "helm_release"

	terraformBlockResource = "resource"
	terraformBlockVariable = "variable"
	terraformBlockLocals   = "locals"
	terraformBlockOutput   = "output"

	// resourceLabelCount is how many labels a resource block carries: its type and its name.
	resourceLabelCount = 2

	// referenceLength is how many steps a `var.name` or `local.name` reference takes.
	referenceLength = 2

	// holdMajorSuffix turns the hold marker into the one that keeps a pin on its major only.
	holdMajorSuffix = "-major"

	// heldByCommentReason is what the pull request says of a pin `autoupdate:hold` keeps where
	// it is, a chart or an image alike.
	heldByCommentReason = "an `autoupdate:hold` comment holds it"
	// heldOnMajorByCommentReason is what it says of a newer major `autoupdate:hold-major`
	// keeps a pin from.
	heldOnMajorByCommentReason = "held on its major by `autoupdate:hold-major`"
)

var (
	// chartNamePattern is the name of a chart as a repository's index lists it. Anything else
	// in `chart` -- a path, `repo/chart`, a URL to an archive -- names no chart of the
	// repository the release reads from.
	chartNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

	// chartVersionPattern is an exact SemVer 2 version, with the leading `v` some charts are
	// released with. A Helm `version` also takes a constraint -- `~> 1.2`, `1.2.x`,
	// `>= 1.0.0` -- which is a range Helm resolves rather than a pin, and is left alone.
	chartVersionPattern = regexp.MustCompile(`^v?(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)` +
		`(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

	// holdCommentPattern is a hold marker, in a comment that follows a pin on its line. What
	// follows the match tells `autoupdate:hold` from `autoupdate:hold-major`.
	holdCommentPattern = regexp.MustCompile(`(?:#|//|/\*)\s*autoupdate:hold\b`)
)

// showcaseDirs are the names of the directories, at any depth, whose module calls deploy
// nothing: examples and tests call a module to show or check it. In a module library the
// deployers are outside the repository, and the module's default is exactly what they get.
//
//nolint:gochecknoglobals // read-only lookup table
var showcaseDirs = map[string]bool{
	"examples": true,
	"example":  true,
	"test":     true,
	"tests":    true,
	"testdata": true,
	"fixtures": true,
}

// pinHold is what the hold markers on the lines of a chart pin's chain, or on an image pin's
// line, ask of it.
type pinHold int

const (
	// holdNone leaves the pin to the run's settings.
	holdNone pinHold = iota
	// holdMajor keeps the pin on its major: `autoupdate:hold-major`.
	holdMajor
	// holdAll keeps the pin where it is: `autoupdate:hold`, which wins over holdMajor.
	holdAll
)

// chartPin is a chart version helm_release resources install, and where it is written: in a
// release, as the default of a variable releases read, or as what a module call passes for
// that variable.
type chartPin struct {
	// repository is the releases' `repository`, as written.
	repository string
	// chart is the chart's name in that repository.
	chart string
	// variable is the variable whose default is the pin, or "".
	variable string
	// module is the module call whose argument is the pin, or "".
	module string
	// input is the Terragrunt input the pin is written for, or "".
	input string
	// offset is where the version starts in the file that holds it, just after its quote.
	offset int
	// hold is the strongest hold marker on a line of the pin's chain.
	hold pinHold
	// blocked says why a release's chain cannot be moved, naming the module call in its way.
	// A pin carrying it names no version: it only reports the chain.
	blocked string
	// releases are the files of the releases that read the version, each once.
	releases []string
}

// sourceFile is a file of the repository and what it holds.
type sourceFile struct {
	path    string
	content string
}

// terraformFile is a .tf file parsed for its blocks.
type terraformFile struct {
	sourceFile

	body *hclsyntax.Body
}

// literalString is a quoted string without interpolation, and where its text sits in its file.
type literalString struct {
	value string
	// start and end delimit the text between the quotes.
	start int
	end   int
	line  int
}

// moduleDir is the .tf files of one directory -- a Terraform module -- which share their
// variables and locals, and the module calls they make.
type moduleDir struct {
	files     []*terraformFile
	variables map[string][]variableDeclaration
	locals    map[string][]hclsyntax.Expression
	calls     []moduleCall
	// outputs are the module's output blocks, by name.
	outputs map[string][]outputDeclaration
}

// outputDeclaration is an output block, and the value it gives.
type outputDeclaration struct {
	file  *terraformFile
	value hclsyntax.Expression
}

// variableDeclaration is a variable block, and the default it declares, if any.
type variableDeclaration struct {
	file         *terraformFile
	defaultValue hclsyntax.Expression
}

// moduleCall is a module block of the repository.
type moduleCall struct {
	file  *terraformFile
	block *hclsyntax.Block
}

// chartScan is what the chart scan reads of a repository: its modules by directory, in the
// order their files come, and the module calls whose source is each directory.
type chartScan struct {
	dirs    []string
	modules map[string]*moduleDir
	callers map[string][]moduleCall
	// terragrunt is the Terragrunt configurations of the repository, which set the variables
	// of the root modules they name.
	terragrunt *terragruntScan
	// allDirs is every directory holding .tf files, in the order they come.
	allDirs []string
	// feeds records, for each variable of each directory, the charts whose chains reach it:
	// what a Terragrunt source with a computed segment may set. Nil until every release has
	// been walked once.
	feeds map[string]map[string]bool
}

// chainWalk is the walk of one release's chain: the chart it installs, and the variables
// already followed, so a cycle of module calls ends.
type chainWalk struct {
	chart   string
	visited map[string]bool
}

// variableKey identifies a variable of the module in dir.
func variableKey(dir, variable string) string {
	return dir + "\x00" + variable
}

// chartKey identifies a chart by its repository and name.
func chartKey(repository, chart string) string {
	return repository + "\x00" + chart
}

// chartRelease is a helm_release whose repository and chart the scan could read.
type chartRelease struct {
	file       *terraformFile
	version    *hclsyntax.Attribute
	repository string
	chart      string
	// variable is the variable of its module the release reads its version from, or "".
	variable string
}

// versionSite is a chart version written as a literal, and what holds it: a release, a
// variable's default, a module call's argument, or a Terragrunt input.
type versionSite struct {
	file     *terraformFile
	literal  literalString
	variable string
	module   string
	input    string
}

// chartChain is every place the version a release installs is written, as far as the
// repository says: the release's own version, or the variable it reads -- its default, what
// each module call of its module passes for it, followed through the callers' own variables
// up to the root modules, and the Terragrunt inputs that set a root module's variable.
type chartChain struct {
	sites []versionSite
	// hold is the strongest hold marker on a line of the chain.
	hold pinHold
	// blocked says, for each branch of the chain the scan cannot follow, why. The rest of the
	// chain still moves.
	blocked []string
}

// join adds another chain's sites, hold and blocked branches to c.
func (c *chartChain) join(other chartChain) {
	c.sites = append(c.sites, other.sites...)
	c.hold = max(c.hold, other.hold)
	c.blocked = append(c.blocked, other.blocked...)
}

// pinLocation identifies a version by the file and the position it is written at.
type pinLocation struct {
	path   string
	offset int
}

// chartPinDraft is a pin while the chains reaching it are gathered.
type chartPinDraft struct {
	site versionSite
	pin  chartPin
	// conflict is set when chains of different charts reach the version, which then cannot be
	// moved for one of them without moving the other.
	conflict bool
}

// blockedChain is a branch of a chain that cannot be moved, reported with the release reading
// it.
type blockedChain struct {
	release chartRelease
	pin     chartPin
}

// chartPinSet gathers the pins chains reach, each once, in the order they are first reached,
// and the chains that cannot be moved.
type chartPinSet struct {
	order    []pinLocation
	drafts   map[pinLocation]*chartPinDraft
	blocked  []blockedChain
	reported map[string]bool
}

// scanChartPins finds the chart versions the helm_release resources of files install, and
// returns those written in the files scope includes.
//
// A version is written in the release, or as the default of the variable of its module it
// reads; then each module call of that module whose source is a path of the repository
// writes it again -- as a literal, or as a variable of the caller's own module, which is
// followed the same way, through its default and its own callers, up to a root module. A
// root module's variable is also set by the Terragrunt configurations of hclFiles that name
// the module as their source, whose literal inputs are part of the chain too. Every place
// written in the chain moves together, a default every caller overrides included, so that
// the chain stays in step. A branch the scan cannot follow -- a call or an input setting the
// variable from an expression -- is reported, or logged, and left as it is; the rest of the
// chain still moves. A call kept with examples or tests deploys nothing and counts for none
// of this.
//
// A release is only considered when its repository is a literal https:// or oci:// URL and
// its chart a name in it, written as a literal or as a local the module sets to one. Every
// other shape -- a computed repository, a chart kept beside the code, a version set from
// outside the repository -- is left alone, and said so at debug level. Every file is read,
// in scope or not: a module call or an input in a file another pull request carries still
// decides which version a release deploys.
func scanChartPins(files, hclFiles []sourceFile, scope entities.PathScope) []depWithContent {
	if !slices.ContainsFunc(files, func(source sourceFile) bool {
		return strings.Contains(source.content, helmReleaseResource)
	}) {
		return nil
	}

	scan := readChartScan(files)
	scan.terragrunt = readTerragrunt(hclFiles)
	scan.feeds = scan.chartFeeds()
	pins := &chartPinSet{
		order:    nil,
		drafts:   make(map[pinLocation]*chartPinDraft),
		blocked:  nil,
		reported: make(map[string]bool),
	}
	for _, dir := range scan.dirs {
		module := scan.modules[dir]
		for _, file := range module.files {
			for _, block := range file.body.Blocks {
				if !isHelmRelease(block) {
					continue
				}
				release, chain, reason := scan.releaseChain(dir, module, file, block)
				if reason != "" {
					logger.Debugf(
						"[terraform] %s: leaving helm_release %q alone: %s",
						file.path,
						block.Labels[1],
						reason,
					)
					continue
				}
				logDivergentChain(release, chain)
				pins.add(release, chain)
			}
		}
	}
	return pins.dependencies(scope)
}

// chartFeeds walks the chain of every release once and records which charts reach each
// variable, so that a Terragrunt input whose source matches several root modules is taken
// for a chain only when every one of them feeds the same chart.
func (s *chartScan) chartFeeds() map[string]map[string]bool {
	feeds := make(map[string]map[string]bool)
	for _, dir := range s.dirs {
		module := s.modules[dir]
		for _, file := range module.files {
			for _, block := range file.body.Blocks {
				if isHelmRelease(block) {
					s.recordFeeds(feeds, dir, module, block)
				}
			}
		}
	}
	return feeds
}

// recordFeeds walks the chain of one release and adds its chart to every variable it reaches.
func (s *chartScan) recordFeeds(
	feeds map[string]map[string]bool,
	dir string,
	module *moduleDir,
	block *hclsyntax.Block,
) {
	walk := s.releaseWalk(module, block)
	if walk == nil {
		return
	}
	s.variableChain(dir, referenceTo(block.Body.Attributes["version"].Expr, "var"), walk)
	for key := range walk.visited {
		if feeds[key] == nil {
			feeds[key] = make(map[string]bool)
		}
		feeds[key][walk.chart] = true
	}
}

// releaseWalk starts the walk of a release whose version reads a variable, or returns nil
// for a release the scan does not follow that way.
func (s *chartScan) releaseWalk(module *moduleDir, block *hclsyntax.Block) *chainWalk {
	attrs := block.Body.Attributes
	repository, reason := releaseRepository(attrs)
	if reason != "" {
		return nil
	}
	chart, reason := module.releaseChart(attrs)
	if reason != "" {
		return nil
	}
	versionAttr, ok := attrs["version"]
	if !ok || referenceTo(versionAttr.Expr, "var") == "" {
		return nil
	}
	return &chainWalk{chart: chartKey(repository, chart), visited: make(map[string]bool)}
}

// computedSourceGuard says why a Terragrunt unit whose source has a computed segment cannot
// be taken for the chain walked to var.variable of the module in dir, or "" when it can:
// every other directory the source matches that declares the variable must feed it into
// the same chart, or the unit's inputs may be meant for another chart.
func (s *chartScan) computedSourceGuard(dir, variable string, walk *chainWalk) func(terragruntUnit) string {
	return func(unit terragruntUnit) string {
		for _, other := range s.allDirs {
			if other == dir || !unit.names(other) || len(s.modules[other].variables[variable]) == 0 {
				continue
			}
			if s.feeds == nil || !s.feeds[variableKey(other, variable)][walk.chart] {
				reason := fmt.Sprintf("the Terragrunt source at `%s` is computed and also names `%s`, "+
					"whose `var.%s` is not known to feed the same chart", unit.sourceLocation(), other, variable)
				if s.feeds != nil {
					logger.Debugf("[terraform] %s: leaving its inputs to %s alone: %s", unit.dir, variable, reason)
				}
				return reason
			}
		}
		return ""
	}
}

// logDivergentChain says when the places a release's chain writes its version hold different
// versions. Each of them still moves on its own, from the version it holds.
func logDivergentChain(release chartRelease, chain chartChain) {
	for _, site := range chain.sites[min(1, len(chain.sites)):] {
		if site.literal.value == chain.sites[0].literal.value {
			continue
		}
		var places []string
		for _, each := range chain.sites {
			places = append(places, fmt.Sprintf("%s:%d (%s)", each.file.path, each.literal.line, each.literal.value))
		}
		logger.Infof("[terraform] the chart %s is pinned at different versions along one chain, "+
			"each moving on its own: %s", release.chart, strings.Join(places, ", "))
		return
	}
}

// readChartScan groups files by directory, in the order they come, and parses the directories
// that may hold a release or a module call. A file that does not parse is left out: a chart
// pin is only ever moved where it was read for certain. The module calls of examples and tests
// are not recorded as callers (inShowcase).
func readChartScan(files []sourceFile) *chartScan {
	var dirs []string
	byDir := make(map[string][]sourceFile)
	for _, source := range files {
		dir := path.Dir(source.path)
		if _, seen := byDir[dir]; !seen {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], source)
	}

	scan := &chartScan{
		dirs:       nil,
		modules:    make(map[string]*moduleDir),
		callers:    make(map[string][]moduleCall),
		terragrunt: nil,
		allDirs:    dirs,
		feeds:      nil,
	}
	for _, dir := range dirs {
		sources := byDir[dir]
		module := parseModuleDir(sources)
		scan.modules[dir] = module
		if !slices.ContainsFunc(sources, func(source sourceFile) bool {
			return strings.Contains(source.content, helmReleaseResource) ||
				strings.Contains(source.content, terraformBlockModule)
		}) {
			continue
		}
		scan.dirs = append(scan.dirs, dir)
		if inShowcase(dir) {
			continue
		}
		for _, call := range module.calls {
			if target := localModuleSource(dir, call.block); target != "" {
				scan.callers[target] = append(scan.callers[target], call)
			}
		}
	}
	return scan
}

// inShowcase reports whether dir is, or sits under, a directory of examples or tests. A module
// call there is no caller: it neither decides whether the module's default deploys nor stands
// in its way, and its own value is left as it is.
func inShowcase(dir string) bool {
	return slices.ContainsFunc(strings.Split(dir, "/"), func(segment string) bool {
		return showcaseDirs[segment]
	})
}

// parseModuleDir parses the files of one directory.
func parseModuleDir(sources []sourceFile) *moduleDir {
	module := &moduleDir{
		files:     nil,
		variables: make(map[string][]variableDeclaration),
		locals:    make(map[string][]hclsyntax.Expression),
		calls:     nil,
		outputs:   make(map[string][]outputDeclaration),
	}
	for _, source := range sources {
		parsed, diags := hclsyntax.ParseConfig([]byte(source.content), source.path, hcl.InitialPos)
		if diags.HasErrors() || parsed == nil {
			continue
		}
		if body, ok := parsed.Body.(*hclsyntax.Body); ok {
			module.add(&terraformFile{sourceFile: source, body: body})
		}
	}
	return module
}

// add records a file of the module, with the variables, locals and module calls it declares.
func (m *moduleDir) add(file *terraformFile) {
	m.files = append(m.files, file)
	for _, block := range file.body.Blocks {
		switch {
		case block.Type == terraformBlockVariable && len(block.Labels) == 1:
			var defaultValue hclsyntax.Expression
			if attr, ok := block.Body.Attributes["default"]; ok {
				defaultValue = attr.Expr
			}
			name := block.Labels[0]
			m.variables[name] = append(m.variables[name], variableDeclaration{file: file, defaultValue: defaultValue})
		case block.Type == terraformBlockLocals:
			for name, attr := range block.Body.Attributes {
				m.locals[name] = append(m.locals[name], attr.Expr)
			}
		case block.Type == terraformBlockModule && len(block.Labels) == 1:
			m.calls = append(m.calls, moduleCall{file: file, block: block})
		case block.Type == terraformBlockOutput && len(block.Labels) == 1:
			if attr, ok := block.Body.Attributes["value"]; ok {
				name := block.Labels[0]
				m.outputs[name] = append(m.outputs[name], outputDeclaration{file: file, value: attr.Expr})
			}
		}
	}
}

// localModuleSource returns the directory of the repository a module call's source names, or
// "" when it names none: Terraform reads a source as a local path only when it starts with
// `./` or `../`.
func localModuleSource(dir string, block *hclsyntax.Block) string {
	attr, ok := block.Body.Attributes["source"]
	if !ok {
		return ""
	}
	literal, ok := stringLiteral(nil, attr.Expr)
	if !ok || (!strings.HasPrefix(literal.value, "./") && !strings.HasPrefix(literal.value, "../")) {
		return ""
	}

	target := path.Join(dir, literal.value)
	if target == ".." || strings.HasPrefix(target, "../") {
		return ""
	}
	return target
}

// releaseChain reads a release's chart and every place the version it installs is written,
// or why the scan cannot follow it.
func (s *chartScan) releaseChain(
	dir string,
	module *moduleDir,
	file *terraformFile,
	block *hclsyntax.Block,
) (chartRelease, chartChain, string) {
	attrs := block.Body.Attributes
	repository, reason := releaseRepository(attrs)
	if reason != "" {
		return chartRelease{}, chartChain{}, reason
	}
	chart, reason := module.releaseChart(attrs)
	if reason != "" {
		return chartRelease{}, chartChain{}, reason
	}
	versionAttr, ok := attrs["version"]
	if !ok {
		return chartRelease{}, chartChain{}, "it pins no version"
	}

	release := chartRelease{file: file, version: versionAttr, repository: repository, chart: chart, variable: ""}
	if literal, isLiteral := stringLiteral(file, versionAttr.Expr); isLiteral {
		site := versionSite{file: file, literal: literal, variable: "", module: "", input: ""}
		return release, chartChain{
			sites:   []versionSite{site},
			hold:    holdOn(file.content, literal.end),
			blocked: nil,
		}, ""
	}

	release.variable = referenceTo(versionAttr.Expr, "var")
	if release.variable == "" {
		return chartRelease{}, chartChain{}, "its version is neither a literal nor a variable"
	}
	walk := &chainWalk{chart: chartKey(repository, chart), visited: make(map[string]bool)}
	chain, reason := s.variableChain(dir, release.variable, walk)
	if reason != "" {
		return chartRelease{}, chartChain{}, "its version reads var." + release.variable + ", " + reason
	}
	chain.hold = max(chain.hold, holdOn(file.content, versionAttr.Expr.Range().End.Byte))
	return release, chain, ""
}

// variableChain finds every place the version read from var.variable of the module in dir is
// written: its default, what each module call of the module passes for it -- a literal, or a
// variable of the caller's own module, followed the same way -- and, for a root module, which
// no module call of the repository calls, what the Terragrunt configurations naming it set.
//
// The default is part of the chain whenever it is a literal, even when every caller sets the
// variable: it then deploys nothing, but moves with the rest so that the chain stays in step.
// The reason returned says why nothing the scan can move deploys the variable -- a default it
// cannot read, or none, while something leaves the variable to it -- and leaves the chain
// empty. walk holds the variables already followed, so a cycle of module calls ends.
func (s *chartScan) variableChain(dir, variable string, walk *chainWalk) (chartChain, string) {
	chain := chartChain{sites: nil, hold: holdNone, blocked: nil}
	key := variableKey(dir, variable)
	if walk.visited[key] {
		return chain, ""
	}
	walk.visited[key] = true

	module := s.modules[dir]
	if module == nil {
		return chain, "which its module does not declare exactly once"
	}
	callers := s.callers[dir]
	deploysDefault := len(callers) == 0
	for _, call := range callers {
		argument, ok := call.block.Body.Attributes[variable]
		if !ok {
			deploysDefault = true
			continue
		}
		chain.join(s.callerChain(call, argument, variable, walk))
	}
	if len(callers) == 0 {
		inputs, setByAll := s.terragrunt.inputChain(dir, variable, s.computedSourceGuard(dir, variable, walk),
			s.dependencyOutputHop(walk))
		chain.join(inputs)
		deploysDefault = !setByAll
	}

	site, hold, reason := module.variableDefault(variable)
	chain.hold = max(chain.hold, hold)
	if reason == "" {
		chain.sites = append([]versionSite{site}, chain.sites...)
		return chain, ""
	}
	if deploysDefault && len(chain.sites) == 0 && len(chain.blocked) == 0 {
		return chartChain{sites: nil, hold: chain.hold, blocked: nil}, reason
	}
	if deploysDefault {
		chain.blocked = append(chain.blocked, fmt.Sprintf("`var.%s` of `%s` is left to its default somewhere, %s",
			variable, dir, reason))
	}
	return chain, ""
}

// callerChain is what a module call passes for the variable a release's chain reads: a
// literal, or a variable of the caller's own module, followed through its default, its own
// callers and the Terragrunt inputs that set it. Anything else is a branch the scan cannot
// follow, which is reported and left as it is.
func (s *chartScan) callerChain(
	call moduleCall,
	argument *hclsyntax.Attribute,
	variable string,
	walk *chainWalk,
) chartChain {
	chain := chartChain{sites: nil, hold: holdOn(call.file.content, argument.Expr.Range().End.Byte), blocked: nil}
	if literal, ok := stringLiteral(call.file, argument.Expr); ok {
		chain.sites = append(chain.sites, versionSite{
			file: call.file, literal: literal, variable: "", module: call.block.Labels[0], input: "",
		})
		return chain
	}

	how := "from an expression"
	if outer := referenceTo(argument.Expr, "var"); outer != "" {
		inner, reason := s.variableChain(path.Dir(call.file.path), outer, walk)
		chain.join(inner)
		if reason == "" {
			return chain
		}
		how = "from `var." + outer + "`, " + reason
	}
	chain.blocked = append(chain.blocked, fmt.Sprintf("the module call at `%s:%d` sets `%s` %s",
		call.file.path, argument.SrcRange.Start.Line, variable, how))
	return chain
}

// variableDefault reads the literal default of the variable the module declares as name, and
// the hold markers on its line, or why it has none the scan can move.
func (m *moduleDir) variableDefault(name string) (versionSite, pinHold, string) {
	declarations := m.variables[name]
	if len(declarations) != 1 {
		return versionSite{}, holdNone, "which its module does not declare exactly once"
	}
	declaration := declarations[0]
	if declaration.defaultValue == nil {
		return versionSite{}, holdNone, "which has no default"
	}

	hold := holdOn(declaration.file.content, declaration.defaultValue.Range().End.Byte)
	literal, ok := stringLiteral(declaration.file, declaration.defaultValue)
	if !ok {
		return versionSite{}, hold, "whose default is not a literal"
	}
	return versionSite{file: declaration.file, literal: literal, variable: name, module: ""}, hold, ""
}

// add records the versions a release's chain reaches, and each branch of it that cannot be
// moved.
func (s *chartPinSet) add(release chartRelease, chain chartChain) {
	for _, blocked := range chain.blocked {
		s.report(release, chain.hold, blocked)
	}
	for _, site := range chain.sites {
		draft := &chartPinDraft{
			site: site,
			pin: chartPin{
				repository: release.repository,
				chart:      release.chart,
				variable:   site.variable,
				module:     site.module,
				input:      site.input,
				offset:     site.literal.start,
				hold:       chain.hold,
				blocked:    "",
				releases:   []string{release.file.path},
			},
			conflict: false,
		}

		location := pinLocation{path: site.file.path, offset: site.literal.start}
		existing, seen := s.drafts[location]
		if !seen {
			s.drafts[location] = draft
			s.order = append(s.order, location)
			continue
		}
		existing.merge(draft)
	}
}

// report records a branch of a chain that cannot be moved, once however many releases of the
// chart read it.
func (s *chartPinSet) report(release chartRelease, hold pinHold, blocked string) {
	key := release.repository + "\x00" + release.chart + "\x00" + blocked
	if s.reported[key] {
		return
	}
	s.reported[key] = true
	s.blocked = append(s.blocked, blockedChain{release: release, pin: chartPin{
		repository: release.repository,
		chart:      release.chart,
		variable:   release.variable,
		module:     "",
		input:      "",
		offset:     0,
		hold:       hold,
		blocked:    blocked,
		releases:   []string{release.file.path},
	}})
}

// merge records another chain reaching the same version.
func (d *chartPinDraft) merge(other *chartPinDraft) {
	if other.pin.repository != d.pin.repository || other.pin.chart != d.pin.chart {
		d.conflict = true
	}
	d.pin.hold = max(d.pin.hold, other.pin.hold)
	for _, release := range other.pin.releases {
		if !slices.Contains(d.pin.releases, release) {
			d.pin.releases = append(d.pin.releases, release)
		}
	}
}

// dependencies states the versions written in the files scope includes as dependencies the
// planner can move, then the branches that cannot be moved, each with the pull request
// carrying the release that reads it.
func (s *chartPinSet) dependencies(scope entities.PathScope) []depWithContent {
	deps := make([]depWithContent, 0, len(s.order)+len(s.blocked))
	for _, location := range s.order {
		draft := s.drafts[location]
		if !scope.Includes(location.path) {
			continue
		}
		if reason := draft.unmovable(); reason != "" {
			logger.Debugf("[terraform] %s:%d: leaving the version of the chart %s alone: %s",
				location.path, draft.site.literal.line, draft.pin.chart, reason)
			continue
		}
		deps = append(deps, draft.dependency())
	}

	for _, chain := range s.blocked {
		if scope.Includes(chain.release.file.path) {
			deps = append(deps, chain.dependency())
		}
	}
	return deps
}

// unmovable says why a version cannot be moved, or is "" when it can.
func (d *chartPinDraft) unmovable() string {
	if d.conflict {
		return "releases of different charts read it"
	}
	if !chartVersionPattern.MatchString(d.site.literal.value) {
		return d.site.literal.value + " is not an exact SemVer version"
	}
	return ""
}

// dependency states the pin as a dependency the planner can move.
func (d *chartPinDraft) dependency() depWithContent {
	pin := d.pin
	return depWithContent{
		Dependency: entities.Dependency{
			Name:       pin.chart,
			Source:     pin.repository,
			CurrentVer: d.site.literal.value,
			LatestVer:  "",
			FilePath:   d.site.file.path,
			Line:       d.site.literal.line,
		},
		FileContent: d.site.file.content,
		Kind:        depKindChart,
		Chart:       &pin,
		Hold:        holdNone,
	}
}

// dependency states the chain as a dependency the planner reports and never moves.
func (c blockedChain) dependency() depWithContent {
	pin := c.pin
	return depWithContent{
		Dependency: entities.Dependency{
			Name:       pin.chart,
			Source:     pin.repository,
			CurrentVer: "",
			LatestVer:  "",
			FilePath:   c.release.file.path,
			Line:       c.release.version.SrcRange.Start.Line,
		},
		FileContent: c.release.file.content,
		Kind:        depKindChart,
		Chart:       &pin,
		Hold:        holdNone,
	}
}

// releaseRepository reads a release's repository, which must be a literal https:// or oci://
// URL.
func releaseRepository(attrs hclsyntax.Attributes) (string, string) {
	attr, ok := attrs["repository"]
	if !ok {
		return "", "it names no repository"
	}
	literal, ok := stringLiteral(nil, attr.Expr)
	if !ok {
		return "", "its repository is not a literal URL"
	}

	location, err := url.Parse(literal.value)
	if err != nil || location.Host == "" || (location.Scheme != "https" && location.Scheme != "oci") {
		return "", "its repository is not an https:// or oci:// URL"
	}
	return literal.value, ""
}

// releaseChart reads a release's chart, which must be the name of a chart of its repository,
// written as a literal or as a local the module sets to one.
func (m *moduleDir) releaseChart(attrs hclsyntax.Attributes) (string, string) {
	attr, ok := attrs["chart"]
	if !ok {
		return "", "it names no chart"
	}

	expr := attr.Expr
	if name := referenceTo(expr, "local"); name != "" {
		definitions := m.locals[name]
		if len(definitions) != 1 {
			return "", "its chart reads local." + name + ", which the module does not set exactly once"
		}
		expr = definitions[0]
	}

	literal, ok := stringLiteral(nil, expr)
	if !ok {
		return "", "its chart is not a literal name"
	}
	if !chartNamePattern.MatchString(literal.value) {
		return "", "its chart is a path or a reference, not the name of a chart of its repository"
	}
	return literal.value, ""
}

// isHelmRelease reports whether block is a helm_release resource.
func isHelmRelease(block *hclsyntax.Block) bool {
	return block.Type == terraformBlockResource &&
		len(block.Labels) == resourceLabelCount &&
		block.Labels[0] == helmReleaseResource
}

// stringLiteral returns the string expr spells out without interpolation. Given the file the
// expression is in, it also requires the text between the quotes to be exactly the value --
// no escape sequence -- so that the text can be rewritten in place.
func stringLiteral(file *terraformFile, expr hclsyntax.Expression) (literalString, bool) {
	template, ok := expr.(*hclsyntax.TemplateExpr)
	if !ok || len(template.Parts) != 1 {
		return literalString{}, false
	}
	part, ok := template.Parts[0].(*hclsyntax.LiteralValueExpr)
	if !ok || !part.Val.IsKnown() || part.Val.IsNull() || part.Val.Type() != cty.String {
		return literalString{}, false
	}

	literal := literalString{
		value: part.Val.AsString(),
		start: part.SrcRange.Start.Byte,
		end:   part.SrcRange.End.Byte,
		line:  part.SrcRange.Start.Line,
	}
	if file != nil && (literal.end > len(file.content) || file.content[literal.start:literal.end] != literal.value) {
		return literalString{}, false
	}
	return literal, true
}

// referenceTo returns the name expr reads from root -- `var.name` or `"${var.name}"` for
// root `var` -- or "" when it reads anything else.
func referenceTo(expr hclsyntax.Expression, root string) string {
	if wrapped, ok := expr.(*hclsyntax.TemplateWrapExpr); ok {
		expr = wrapped.Wrapped
	}
	traversal, ok := expr.(*hclsyntax.ScopeTraversalExpr)
	if !ok || len(traversal.Traversal) != referenceLength || traversal.Traversal.RootName() != root {
		return ""
	}
	attr, ok := traversal.Traversal[1].(hcl.TraverseAttr)
	if !ok {
		return ""
	}
	return attr.Name
}

// holdOn reads the hold markers in a comment that follows position end on its line, and
// returns the strongest.
func holdOn(content string, end int) pinHold {
	if end < 0 || end > len(content) {
		return holdNone
	}
	rest := content[end:]
	if newline := strings.IndexByte(rest, '\n'); newline >= 0 {
		rest = rest[:newline]
	}

	hold := holdNone
	for _, match := range holdCommentPattern.FindAllStringIndex(rest, -1) {
		hold = max(hold, markerHold(rest[match[1]:]))
	}
	return hold
}

// markerHold reads what a hold marker asks from the text after `autoupdate:hold`: the
// `-major` suffix keeps the pin on its major, and the marker alone, or with any other suffix,
// keeps it where it is, the safer reading of a marker misspelt.
func markerHold(after string) pinHold {
	suffix, ok := strings.CutPrefix(after, holdMajorSuffix)
	if ok && (suffix == "" || !continuesMarker(suffix[0])) {
		return holdMajor
	}
	return holdAll
}

// continuesMarker reports whether c would carry on a marker's name, so that
// `autoupdate:hold-majority` is not read as `autoupdate:hold-major`.
func continuesMarker(c byte) bool {
	return c == '-' || c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}
