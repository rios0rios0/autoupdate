package terraform

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	logger "github.com/sirupsen/logrus"
	"github.com/zclconf/go-cty/cty"
)

const (
	terragruntBlockTerraform = "terraform"
	terragruntBlockInclude   = "include"
	terragruntInputs         = "inputs"
	terragruntBlockDep       = "dependency"

	// terragruntDefaultParent is the file find_in_parent_folders looks for when it is given
	// no name.
	terragruntDefaultParent = "terragrunt.hcl"

	// terragruntMerge is the function that combines several input objects into one.
	terragruntMerge = "merge"

	// sourceSegmentPlaceholder stands, while a source is turned into a pattern, for a path
	// segment Terragrunt computes.
	sourceSegmentPlaceholder = "\x00"
)

// terragruntRootFunctions are the functions that return the repository's root, which a
// source may start with.
//
//nolint:gochecknoglobals // read-only lookup table
var terragruntRootFunctions = map[string]bool{
	"get_repo_root":         true,
	"get_path_to_repo_root": true,
}

// terragruntDirFunctions are the functions that return the directory of the configuration
// Terragrunt runs, which a path may start with.
//
//nolint:gochecknoglobals // read-only lookup table
var terragruntDirFunctions = map[string]bool{
	"get_terragrunt_dir":          true,
	"get_original_terragrunt_dir": true,
}

// terragruntConfig is a Terragrunt configuration file: the root module its terraform block
// names, the configurations it includes, its inputs and its locals.
type terragruntConfig struct {
	file *terraformFile
	// source is the terraform block's source, or nil.
	source hclsyntax.Expression
	// includes are the paths of the configurations it includes that the scan could resolve.
	includes []string
	inputs   hclsyntax.Expression
	locals   map[string][]hclsyntax.Expression
	// dependencies are the config_path of each dependency block, by name.
	dependencies map[string]hclsyntax.Expression
}

// terragruntScan is the Terragrunt configurations of a repository, in the order their files
// come.
type terragruntScan struct {
	order   []string
	configs map[string]*terragruntConfig
	// included holds the configurations another one includes: they are shared parts of the
	// configurations including them, not configurations of their own.
	included map[string]bool
}

// readTerragrunt parses the Terragrunt configurations among files. A file that does not
// parse, a Terraform test or mock file, a lock file and a file kept with examples or tests
// are left out.
func readTerragrunt(files []sourceFile) *terragruntScan {
	scan := &terragruntScan{order: nil, configs: make(map[string]*terragruntConfig), included: make(map[string]bool)}
	includes := make(map[string][]hclsyntax.Expression)
	for _, source := range files {
		if !isTerragruntConfig(source.path) {
			continue
		}
		config, paths := parseTerragruntConfig(source)
		if config == nil {
			continue
		}
		scan.order = append(scan.order, source.path)
		scan.configs[source.path] = config
		includes[source.path] = paths
	}

	for _, configPath := range scan.order {
		for _, expr := range includes[configPath] {
			included := scan.resolveInclude(configPath, expr)
			if included == "" {
				logger.Debugf("[terraform] %s: cannot tell which configuration an include names", configPath)
				continue
			}
			scan.configs[configPath].includes = append(scan.configs[configPath].includes, included)
			scan.included[included] = true
		}
	}
	return scan
}

// parseTerragruntConfig parses a configuration, and returns it with the paths its includes
// name, or nil when it does not parse.
func parseTerragruntConfig(source sourceFile) (*terragruntConfig, []hclsyntax.Expression) {
	parsed, diags := hclsyntax.ParseConfig([]byte(source.content), source.path, hcl.InitialPos)
	if diags.HasErrors() || parsed == nil {
		return nil, nil
	}
	body, ok := parsed.Body.(*hclsyntax.Body)
	if !ok {
		return nil, nil
	}

	config := &terragruntConfig{
		file:         &terraformFile{sourceFile: source, body: body},
		source:       nil,
		includes:     nil,
		inputs:       nil,
		locals:       make(map[string][]hclsyntax.Expression),
		dependencies: make(map[string]hclsyntax.Expression),
	}
	if attr, found := body.Attributes[terragruntInputs]; found {
		config.inputs = attr.Expr
	}
	var includes []hclsyntax.Expression
	for _, block := range body.Blocks {
		switch block.Type {
		case terragruntBlockTerraform:
			if attr, found := block.Body.Attributes["source"]; found {
				config.source = attr.Expr
			}
		case terragruntBlockInclude:
			if attr, found := block.Body.Attributes["path"]; found {
				includes = append(includes, attr.Expr)
			}
		case terragruntBlockDep:
			if attr, found := block.Body.Attributes["config_path"]; found && len(block.Labels) == 1 {
				config.dependencies[block.Labels[0]] = attr.Expr
			}
		case terraformBlockLocals:
			for name, attr := range block.Body.Attributes {
				config.locals[name] = append(config.locals[name], attr.Expr)
			}
		}
	}
	return config, includes
}

// isTerragruntConfig reports whether the .hcl file at filePath may be a Terragrunt
// configuration that deploys something.
func isTerragruntConfig(filePath string) bool {
	base := path.Base(filePath)
	return strings.HasSuffix(base, ".hcl") && !strings.HasPrefix(base, ".terraform") &&
		!strings.Contains("/"+filePath, "/.terragrunt-cache/") && deploysImagePins(filePath)
}

// resolveInclude returns the path of the configuration an include of the configuration at
// configPath names, or "" when the scan cannot tell: a call to find_in_parent_folders, a path
// relative to the configuration, or one from the repository's root.
func (t *terragruntScan) resolveInclude(configPath string, expr hclsyntax.Expression) string {
	dir := path.Dir(configPath)
	if call, ok := expr.(*hclsyntax.FunctionCallExpr); ok {
		return t.findInParentFolders(dir, call)
	}

	resolved, ok := localPath(dir, expr)
	if !ok || strings.Contains(resolved, sourceSegmentPlaceholder) {
		return ""
	}
	if _, found := t.configs[resolved]; !found {
		return ""
	}
	return resolved
}

// findInParentFolders evaluates a call to find_in_parent_folders made from dir: the nearest
// configuration of that name in a directory above it, or "" when there is none or the call
// is another one.
func (t *terragruntScan) findInParentFolders(dir string, call *hclsyntax.FunctionCallExpr) string {
	if call.Name != "find_in_parent_folders" || len(call.Args) > 1 {
		return ""
	}
	name := terragruntDefaultParent
	if len(call.Args) == 1 {
		literal, isLiteral := stringLiteral(nil, call.Args[0])
		if !isLiteral {
			return ""
		}
		name = literal.value
	}
	for parent := path.Dir(dir); ; parent = path.Dir(parent) {
		candidate := path.Join(parent, name)
		if _, found := t.configs[candidate]; found {
			return candidate
		}
		if parent == "." || parent == "/" {
			return ""
		}
	}
}

// inputChain finds what the Terragrunt configurations whose source is the root module in dir
// set its variable to: every literal of their inputs that reaches it. A configuration whose
// source has a computed segment is taken only when guard finds nothing against it; otherwise
// it is a branch the scan cannot follow, which neither moves nor counts as setting the
// variable. setByAll reports whether at least one configuration names the module and every
// one that does sets the variable, so that the module's default deploys nowhere.
func (t *terragruntScan) inputChain(
	dir, variable string,
	guard func(terragruntUnit) string,
	hop outputHop,
) (chartChain, bool) {
	chain := chartChain{sites: nil, hold: holdNone, blocked: nil}
	if t == nil {
		return chain, false
	}

	matched, setByAll := false, true
	for _, configPath := range t.order {
		if t.included[configPath] {
			continue
		}
		unit := t.unit(configPath)
		if !unit.names(dir) {
			continue
		}
		matched = true
		if unit.computed() {
			if reason := guard(unit); reason != "" {
				chain.blocked = append(chain.blocked, reason)
				setByAll = false
				continue
			}
		}
		sets := false
		for _, config := range unit.configs {
			found := config.inputChain(variable, &chain, func(value hclsyntax.Expression) (chartChain, bool) {
				if hop == nil {
					return chartChain{sites: nil, hold: holdNone, blocked: nil}, false
				}
				return hop(unit, config, value)
			})
			sets = sets || found
		}
		setByAll = setByAll && sets
	}
	return chain, matched && setByAll
}

// terragruntUnit is a configuration Terragrunt runs and the configurations it includes.
type terragruntUnit struct {
	// dir is the directory of the configuration Terragrunt runs.
	dir     string
	configs []*terragruntConfig
	source  hclsyntax.Expression
	// sourceFile is the configuration the source is written in.
	sourceFile *terragruntConfig
}

// unit gathers the configuration at configPath and those it includes, and the source that
// applies to them: its own, or that of the first configuration it includes that has one.
func (t *terragruntScan) unit(configPath string) terragruntUnit {
	config := t.configs[configPath]
	unit := terragruntUnit{
		dir:        path.Dir(configPath),
		configs:    []*terragruntConfig{config},
		source:     config.source,
		sourceFile: config,
	}
	for _, included := range config.includes {
		other := t.configs[included]
		unit.configs = append(unit.configs, other)
		if unit.source == nil {
			unit.source, unit.sourceFile = other.source, other
		}
	}
	return unit
}

// sourcePath reads the unit's source, in the context of the file it is written in.
func (u terragruntUnit) sourcePath() (string, bool) {
	return localPathIn(u.pathContext(u.sourceFile), u.source)
}

// pathContext is where a path written in config, one of the unit's configurations, is read.
// path_relative_to_include() is relative to the included file: config's own directory when
// config is included, and that of the first file the unit includes when config is the unit's
// own -- unreadable then when it includes nothing that resolved.
func (u terragruntUnit) pathContext(config *terragruntConfig) pathContext {
	configDir := path.Dir(config.file.path)
	if config != u.configs[0] {
		return pathContext{dir: u.dir, configDir: configDir}
	}
	if len(u.configs) > 1 {
		return pathContext{dir: u.dir, configDir: path.Dir(u.configs[1].file.path)}
	}
	return pathContext{dir: u.dir, configDir: ""}
}

// computed reports whether the unit's source has a segment Terragrunt computes.
func (u terragruntUnit) computed() bool {
	if u.source == nil {
		return false
	}
	resolved, ok := u.sourcePath()
	return ok && strings.Contains(resolved, sourceSegmentPlaceholder)
}

// sourceLocation names the file and line the unit's source is written at.
func (u terragruntUnit) sourceLocation() string {
	return fmt.Sprintf("%s:%d", u.sourceFile.file.path, u.source.Range().Start.Line)
}

// names reports whether the unit's source is the module in dir: a path of the repository,
// written from its root or relative to the configuration Terragrunt runs, where a segment
// Terragrunt computes stands for any one segment.
func (u terragruntUnit) names(dir string) bool {
	if u.source == nil {
		return false
	}
	resolved, ok := u.sourcePath()
	if !ok {
		return false
	}

	segments := strings.Split(resolved, sourceSegmentPlaceholder)
	for index, segment := range segments {
		segments[index] = regexp.QuoteMeta(segment)
	}
	pattern, err := regexp.Compile("^" + strings.Join(segments, "[^/]+") + "$")
	return err == nil && pattern.MatchString(dir)
}

// localPath reads a path of the repository from expr: a literal relative to dir, the
// directory of the configuration Terragrunt runs, or a template starting with a function
// returning the repository's root or dir. Calls of basename and dirname on dir are
// evaluated; any other call makes the path unreadable. A segment written as any other
// interpolation -- a local, say -- is the placeholder, standing for any one segment; one
// sharing a segment with text makes the path unreadable. Terragrunt's `//`, which splits a module's path from what it
// downloads with it, is read as a plain separator.
func localPath(dir string, expr hclsyntax.Expression) (string, bool) {
	return localPathIn(pathContext{dir: dir, configDir: ""}, expr)
}

// pathContext is where a path is read: the directory of the configuration Terragrunt runs,
// and that of the file the path is written in, which an included file does not share, or ""
// when it is not known.
type pathContext struct {
	dir       string
	configDir string
}

// localPathIn reads a path the way localPath does, in context, where
// path_relative_to_include() is also read: the path from the file it is written in to the
// configuration Terragrunt runs.
func localPathIn(context pathContext, expr hclsyntax.Expression) (string, bool) {
	dir := context.dir
	var parts []hclsyntax.Expression
	switch typed := expr.(type) {
	case *hclsyntax.TemplateExpr:
		parts = typed.Parts
	case *hclsyntax.TemplateWrapExpr:
		parts = []hclsyntax.Expression{typed.Wrapped}
	default:
		return "", false
	}

	written, rooted, ok := writePath(context, parts)
	if !ok || strings.Contains(written, "::") || strings.Contains(written, "?") {
		return "", false
	}
	var resolved string
	switch {
	case rooted:
		resolved = path.Clean(strings.TrimPrefix(written, "/"))
	case strings.HasPrefix(written, "./") || strings.HasPrefix(written, "../"):
		resolved = path.Join(dir, written)
	default:
		return "", false
	}
	if resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return "", false
	}
	return resolved, true
}

// writePath spells out the parts of a path template, a segment Terragrunt computes as the
// placeholder, with `//` read as `/`, and reports whether it starts from the repository's
// root or from dir, both relative to the root.
func writePath(context pathContext, parts []hclsyntax.Expression) (string, bool, bool) {
	var sb strings.Builder
	rooted := false
	for index, part := range parts {
		if text, ok := literalPart(part); ok {
			sb.WriteString(text)
			continue
		}
		if call, ok := part.(*hclsyntax.FunctionCallExpr); ok {
			text, fromRoot, known := writeCall(context, call, index == 0)
			if !known {
				return "", false, false
			}
			rooted = rooted || fromRoot
			sb.WriteString(text)
			continue
		}
		if !isWholeSegment(sb.String(), parts[index+1:]) {
			return "", false, false
		}
		sb.WriteString(sourceSegmentPlaceholder)
	}
	return strings.ReplaceAll(sb.String(), "//", "/"), rooted, true
}

// writeCall spells out a call in a path template, and reports whether the path then starts
// from the repository's root or from the configuration's directory, which only a call that
// starts the path can do.
func writeCall(context pathContext, call *hclsyntax.FunctionCallExpr, first bool) (string, bool, bool) {
	if first && len(call.Args) == 0 && terragruntRootFunctions[call.Name] {
		return "", true, true
	}
	if call.Name == "path_relative_to_include" && len(call.Args) == 0 {
		relative, known := relativeToInclude(context)
		return relative, false, known
	}
	value, known := evaluatePathCall(call, context.dir)
	return value, first, known
}

// relativeToInclude evaluates path_relative_to_include(): the path from the directory of the
// file it is written in to the configuration Terragrunt runs, "." when they are the same.
func relativeToInclude(context pathContext) (string, bool) {
	if context.configDir == "" {
		return "", false
	}
	if context.dir == context.configDir {
		return ".", true
	}
	if context.configDir == "." {
		return context.dir, true
	}
	relative, found := strings.CutPrefix(context.dir, context.configDir+"/")
	return relative, found
}

// isWholeSegment reports whether an interpolation written after before, and followed by the
// parts after it, makes up a whole path segment.
func isWholeSegment(before string, after []hclsyntax.Expression) bool {
	if before != "" && !strings.HasSuffix(before, "/") {
		return false
	}
	if len(after) == 0 {
		return true
	}
	next, ok := literalPart(after[0])
	return ok && strings.HasPrefix(next, "/")
}

// evaluatePathCall evaluates a call returning a path, relative to the repository's root:
// the directory of the configuration Terragrunt runs, dir, and basename or dirname of one.
func evaluatePathCall(call *hclsyntax.FunctionCallExpr, dir string) (string, bool) {
	if len(call.Args) == 0 {
		return dir, terragruntDirFunctions[call.Name]
	}
	inner, ok := call.Args[0].(*hclsyntax.FunctionCallExpr)
	if len(call.Args) != 1 || !ok {
		return "", false
	}
	value, known := evaluatePathCall(inner, dir)
	if !known {
		return "", false
	}
	switch call.Name {
	case "basename":
		return path.Base(value), true
	case "dirname":
		return path.Dir(value), true
	}
	return "", false
}

// literalPart returns the text of a template's literal part.
func literalPart(part hclsyntax.Expression) (string, bool) {
	literal, ok := part.(*hclsyntax.LiteralValueExpr)
	if !ok || !literal.Val.IsKnown() || literal.Val.IsNull() || !literal.Val.Type().Equals(cty.String) {
		return "", false
	}
	return literal.Val.AsString(), true
}

// inputChain adds to chain every literal the configuration's inputs set variable to, and
// reports whether they set it at all. Inputs written as an object, or as a merge of objects,
// are read; within them a value is a literal, a local holding one, or an entry of a local map
// of literals -- every entry, when the key is computed. Anything else is a branch the scan
// cannot follow, logged, reported and left.
func (c *terragruntConfig) inputChain(variable string, chain *chartChain, follow inputFollower) bool {
	if c.inputs == nil {
		return false
	}

	found := false
	for _, object := range c.inputObjects() {
		for _, item := range object.Items {
			if objectKey(item.KeyExpr) != variable {
				continue
			}
			found = true
			chain.hold = max(chain.hold, holdOn(c.file.content, item.ValueExpr.Range().End.Byte))
			c.addValueSites(variable, item.ValueExpr, chain, follow)
		}
	}
	return found
}

// inputObjects reads the objects the configuration's inputs are made of.
func (c *terragruntConfig) inputObjects() []*hclsyntax.ObjectConsExpr {
	call, ok := c.inputs.(*hclsyntax.FunctionCallExpr)
	if !ok {
		return c.objectsOf(c.inputs)
	}
	if call.Name != terragruntMerge {
		logger.Debugf("[terraform] %s: cannot read inputs set by %s()", c.file.path, call.Name)
		return nil
	}

	var objects []*hclsyntax.ObjectConsExpr
	for _, argument := range call.Args {
		objects = append(objects, c.objectsOf(argument)...)
	}
	return objects
}

// objectsOf reads the objects expr spells out: an object, or a local holding one -- every one
// of a local map, when it is indexed by a computed key.
func (c *terragruntConfig) objectsOf(expr hclsyntax.Expression) []*hclsyntax.ObjectConsExpr {
	if object, ok := expr.(*hclsyntax.ObjectConsExpr); ok {
		return []*hclsyntax.ObjectConsExpr{object}
	}

	values, ok := c.localValues(expr)
	if !ok {
		logger.Debugf("[terraform] %s:%d: cannot read the inputs set there",
			c.file.path, expr.Range().Start.Line)
		return nil
	}
	var objects []*hclsyntax.ObjectConsExpr
	for _, value := range values {
		if object, isObject := value.(*hclsyntax.ObjectConsExpr); isObject {
			objects = append(objects, object)
		}
	}
	return objects
}

// addValueSites adds to chain the literals an input's value reaches.
func (c *terragruntConfig) addValueSites(
	variable string,
	value hclsyntax.Expression,
	chain *chartChain,
	follow inputFollower,
) {
	values := []hclsyntax.Expression{value}
	if _, ok := stringLiteral(c.file, value); !ok {
		resolved, isLocal := c.localValues(value)
		if !isLocal {
			if followed, handled := follow(value); handled {
				chain.join(followed)
				return
			}
			c.leave(variable, value, chain)
			return
		}
		values = resolved
	}

	for _, each := range values {
		literal, ok := stringLiteral(c.file, each)
		if !ok {
			c.leave(variable, each, chain)
			continue
		}
		chain.hold = max(chain.hold, holdOn(c.file.content, literal.end))
		chain.sites = append(chain.sites, versionSite{
			file: c.file, literal: literal, variable: "", module: "", input: variable,
		})
	}
}

// leave records an input the scan cannot read as a branch of the chain it cannot follow:
// logged, listed under Not applied with the release, and left as it is.
func (c *terragruntConfig) leave(variable string, value hclsyntax.Expression, chain *chartChain) {
	line := value.Range().Start.Line
	logger.Debugf("[terraform] %s:%d: leaving the input %s alone: it is neither a literal nor a local holding one",
		c.file.path, line, variable)
	chain.blocked = append(chain.blocked, fmt.Sprintf("the Terragrunt input at `%s:%d` sets `%s` from an expression",
		c.file.path, line, variable))
}

// localValues reads the values a reference to the configuration's locals reaches:
// `local.name`, then any number of `.key` or `["key"]` steps into objects, the last of which
// may take a computed key -- `local.name[local.other]` -- which reaches every value of the
// object. The local must be set exactly once in the file.
func (c *terragruntConfig) localValues(expr hclsyntax.Expression) ([]hclsyntax.Expression, bool) {
	if wrapped, ok := expr.(*hclsyntax.TemplateWrapExpr); ok {
		expr = wrapped.Wrapped
	}

	switch typed := expr.(type) {
	case *hclsyntax.ScopeTraversalExpr:
		return c.traverseLocal(typed.Traversal)
	case *hclsyntax.IndexExpr:
		collections, ok := c.localValues(typed.Collection)
		if !ok || len(collections) != 1 {
			return nil, false
		}
		object, isObject := collections[0].(*hclsyntax.ObjectConsExpr)
		if !isObject {
			return nil, false
		}
		if key, isLiteral := stringLiteral(nil, typed.Key); isLiteral {
			return objectValue(object, key.value)
		}
		values := make([]hclsyntax.Expression, 0, len(object.Items))
		for _, item := range object.Items {
			values = append(values, item.ValueExpr)
		}
		return values, true
	}
	return nil, false
}

// traverseLocal follows a `local.name.key["key"]` traversal through the configuration's
// locals.
func (c *terragruntConfig) traverseLocal(traversal hcl.Traversal) ([]hclsyntax.Expression, bool) {
	if len(traversal) < referenceLength || traversal.RootName() != "local" {
		return nil, false
	}
	name, ok := traversal[1].(hcl.TraverseAttr)
	if !ok || len(c.locals[name.Name]) != 1 {
		return nil, false
	}

	value := c.locals[name.Name][0]
	for _, step := range traversal[referenceLength:] {
		var key string
		switch typed := step.(type) {
		case hcl.TraverseAttr:
			key = typed.Name
		case hcl.TraverseIndex:
			if !typed.Key.IsKnown() || typed.Key.IsNull() || !typed.Key.Type().Equals(cty.String) {
				return nil, false
			}
			key = typed.Key.AsString()
		default:
			return nil, false
		}
		object, isObject := value.(*hclsyntax.ObjectConsExpr)
		if !isObject {
			return nil, false
		}
		values, found := objectValue(object, key)
		if !found {
			return nil, false
		}
		value = values[0]
	}
	return []hclsyntax.Expression{value}, true
}

// objectValue returns the value an object sets key to.
func objectValue(object *hclsyntax.ObjectConsExpr, key string) ([]hclsyntax.Expression, bool) {
	for _, item := range object.Items {
		if objectKey(item.KeyExpr) == key {
			return []hclsyntax.Expression{item.ValueExpr}, true
		}
	}
	return nil, false
}

// objectKey reads an object's key written as a bare name or a literal, or "" for any other.
func objectKey(expr hclsyntax.Expression) string {
	if keyExpr, ok := expr.(*hclsyntax.ObjectConsKeyExpr); ok {
		if keyword := hcl.ExprAsKeyword(keyExpr.Wrapped); keyword != "" {
			return keyword
		}
		expr = keyExpr.Wrapped
	}
	if literal, ok := stringLiteral(nil, expr); ok {
		return literal.value
	}
	return ""
}
