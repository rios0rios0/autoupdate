package dockerfile

import (
	"path"
	"regexp"
	"strings"
)

const keywordRun = "RUN"

var (
	// packageNamePattern is a Debian package name.
	packageNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	// literalVersionPattern is a version written out in full: no wildcard, no
	// expansion.
	literalVersionPattern = regexp.MustCompile(`^[A-Za-z0-9.+~:-]+$`)
	// argReferencePattern is a version that is exactly one ARG: `${NAME}` or
	// `$NAME`.
	argReferencePattern = regexp.MustCompile(`^\$(?:\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))$`)
	// holdMarkerPattern is a hold marker in a comment.
	holdMarkerPattern = regexp.MustCompile(`#\s*autoupdate:hold(-major)?(?:[^A-Za-z0-9_-]|$)`)
	// envAssignmentPattern is a variable assignment in front of a command.
	envAssignmentPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// aptPin is one `package=version` argument of an apt install, or the ARG
// default such an argument reads its version from.
type aptPin struct {
	pkg      string
	current  string
	filePath string
	line     int

	// start and end are the file offsets of the version text a rewrite
	// replaces: the argument's version, or the ARG's default.
	start, end int
	// argName is the ARG the version is read from, "" for a literal.
	argName string

	stage     aptStage
	holdAll   bool
	holdMajor bool
}

// aptSkip is a pin this package found and will not move, with the reason.
type aptSkip struct {
	filePath string
	line     int
	pkg      string
	reason   string
}

// aptStage is what is known, at one point of a build stage, about where its
// packages can come from.
type aptStage struct {
	name   string
	archs  []string
	distro *baseDistro
	groups []*aptSourceGroup
	// unreadable holds why a source of this stage cannot be read with
	// certainty; any entry makes every later pin of the stage unattributable.
	unreadable []string
}

// snapshot copies the stage, so that later instructions do not change what a
// pin found earlier was attributed against.
func (s *aptStage) snapshot() aptStage {
	copied := *s
	copied.archs = append([]string(nil), s.archs...)
	copied.groups = append([]*aptSourceGroup(nil), s.groups...)
	copied.unreadable = append([]string(nil), s.unreadable...)
	return copied
}

// argDeclaration is one `NAME[=default]` of an ARG instruction.
type argDeclaration struct {
	name       string
	value      string
	hasDefault bool
	literal    bool
	start, end int
	line       int
	stage      int
	order      int
}

// aptScanner reads one Dockerfile for apt pins.
type aptScanner struct {
	filePath string
	content  string
	lines    []physicalLine
	index    lineIndex

	stages []*aptStage
	args   []argDeclaration
	pins   []aptPin
	skips  []aptSkip

	// expansionText is every instruction's text, searched for the uses of an
	// ARG a pin reads.
	expansionText strings.Builder
}

// scanAptPins finds the apt pins of one Dockerfile and the pins it cannot
// attribute.
func scanAptPins(content, filePath string) ([]aptPin, []aptSkip) {
	if !strings.Contains(content, "apt") || !strings.Contains(content, "install") {
		return nil, nil
	}

	instructions, ok := parseInstructions(content)
	if !ok {
		return nil, []aptSkip{{filePath: filePath, line: 1, reason: "the file changes the escape character"}}
	}

	scanner := &aptScanner{
		filePath: filePath, content: content,
		lines: splitPhysicalLines(content), index: newLineIndex(content),
	}
	for order := range instructions {
		scanner.read(&instructions[order], order)
	}
	scanner.checkArgUses()

	return scanner.pins, scanner.skips
}

func (s *aptScanner) read(instruction *dockerInstruction, order int) {
	s.expansionText.WriteString(instruction.body + "\n" + instruction.heredoc + "\n")

	switch instruction.keyword {
	case "FROM":
		s.startStage(instruction)
	case "ARG":
		s.readArgs(instruction, order)
	case keywordRun:
		s.readRun(instruction, order)
	case "COPY", "ADD":
		if strings.Contains(instruction.body, "/etc/apt/") {
			s.markUnreadable("a COPY or ADD instruction writes under /etc/apt")
		}
	}
}

// currentStage returns the stage being read, nil before the first FROM.
func (s *aptScanner) currentStage() *aptStage {
	if len(s.stages) == 0 {
		return nil
	}
	return s.stages[len(s.stages)-1]
}

func (s *aptScanner) markUnreadable(reason string) {
	if stage := s.currentStage(); stage != nil {
		stage.unreadable = append(stage.unreadable, reason)
	}
}

func (s *aptScanner) skip(line int, pkg, reason string) {
	s.skips = append(s.skips, aptSkip{filePath: s.filePath, line: line, pkg: pkg, reason: reason})
}

// startStage reads a FROM instruction: the base image, or an earlier stage
// whose sources the new one inherits, and the platform it is built for.
func (s *aptScanner) startStage(instruction *dockerInstruction) {
	var platform, image, name string
	words := wordsOf(instruction.body)
	for index := 0; index < len(words); index++ {
		word := words[index]
		switch {
		case strings.HasPrefix(word, "--platform="):
			platform = strings.TrimPrefix(word, "--platform=")
		case strings.EqualFold(word, "AS") && index+1 < len(words):
			name = words[index+1]
			index++
		case image == "" && !strings.HasPrefix(word, "--"):
			image = word
		}
	}

	stage := &aptStage{name: name, archs: defaultBuildArchitectures()}
	if parent := s.stageNamed(image); parent != nil {
		*stage = parent.snapshot()
		stage.name = name
	} else if !strings.Contains(image, "$") {
		if distro, certain := baseDistroOf(image); certain {
			stage.distro = distro
			stage.groups = []*aptSourceGroup{distroArchive(distro)}
		}
	}
	if archs, literal := platformArchitectures(platform); literal {
		stage.archs = archs
	}
	s.stages = append(s.stages, stage)
}

func (s *aptScanner) stageNamed(name string) *aptStage {
	for _, stage := range s.stages {
		if stage.name != "" && strings.EqualFold(stage.name, name) {
			return stage
		}
	}
	return nil
}

// wordsOf splits an instruction body on blanks.
func wordsOf(body string) []string { return strings.Fields(body) }

// readArgs records the declarations of an ARG instruction.
func (s *aptScanner) readArgs(instruction *dockerInstruction, order int) {
	for _, token := range tokenizeShell(instruction.body) {
		if token.operator != "" {
			continue
		}
		word := token.word
		name, value, hasDefault := strings.Cut(word.text, "=")
		declaration := argDeclaration{
			name: name, hasDefault: hasDefault, stage: len(s.stages) - 1, order: order,
			line: s.index.lineOf(instruction.offsets[word.start]),
		}
		if hasDefault {
			valueStart, valueEnd := word.start+len(name)+1, word.end
			if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) && len(value) >= 2 {
				value, valueStart, valueEnd = value[1:len(value)-1], valueStart+1, valueEnd-1
			}
			start, end, contiguous := instruction.fileSpan(valueStart, valueEnd)
			declaration.value, declaration.start, declaration.end = value, start, end
			declaration.literal = contiguous && literalVersionPattern.MatchString(value)
		}
		s.args = append(s.args, declaration)
	}
}

// readRun reads a RUN instruction: the sources it writes, then the pins of its
// apt installs, in the order the shell runs them.
func (s *aptScanner) readRun(instruction *dockerInstruction, order int) {
	stage := s.currentStage()
	if stage == nil {
		return
	}

	if instruction.isHeredoc || strings.HasPrefix(strings.TrimSpace(instruction.body), "[") {
		text := instruction.body + "\n" + instruction.heredoc
		if mentionsAptSources(text) {
			s.markUnreadable("a here-document or exec-form RUN changes the apt sources")
		}
		if strings.Contains(text, "install") && strings.Contains(text, "=") && strings.Contains(text, "apt") {
			s.skip(instruction.line, "", "apt installs in a here-document or exec-form RUN are not read")
		}
		return
	}

	for _, pipeline := range splitShell(instruction.body) {
		s.readSourceWrites(pipeline, stage)
		for _, command := range pipeline {
			s.readInstall(instruction, command, stage, order)
		}
	}
}

// mentionsAptSources reports whether text names the apt source files or a tool
// that edits them.
func mentionsAptSources(text string) bool {
	return strings.Contains(text, "/etc/apt/sources.list") || strings.Contains(text, "add-apt-repository") ||
		(strings.Contains(text, "/etc/apt/") && strings.Contains(text, ".sources"))
}

// readSourceWrites reads the apt sources a pipeline writes. A pipeline that
// changes the sources in a way this package cannot read makes the rest of the
// stage unattributable.
func (s *aptScanner) readSourceWrites(pipeline shellPipeline, stage *aptStage) {
	if !pipelineWritesSources(pipeline) {
		for _, command := range pipeline {
			for _, word := range command.words {
				if mentionsAptSources(word.text) {
					stage.unreadable = append(stage.unreadable, "a command changes the apt sources: "+word.text)
					return
				}
			}
		}
		return
	}

	text, ok := pipelineSourceText(pipeline, stageResolver(stage.distro))
	if !ok {
		stage.unreadable = append(stage.unreadable, "the text written to an apt source file is not literal")
		return
	}
	groups, reason := parseSourceContent(text)
	if reason != "" {
		stage.unreadable = append(stage.unreadable, reason)
		return
	}
	stage.groups = append(stage.groups, groups...)
}

// pipelineWritesSources reports whether a pipeline writes an apt source file,
// by redirection or through `tee`.
func pipelineWritesSources(pipeline shellPipeline) bool {
	for _, command := range pipeline {
		for _, redirect := range command.redirects {
			if strings.HasPrefix(redirect.operator, ">") && isSourcePath(redirect.target.text) {
				return true
			}
		}
		if commandName(command) == "tee" {
			for _, word := range command.words[1:] {
				if isSourcePath(word.text) {
					return true
				}
			}
		}
	}
	return false
}

func isSourcePath(text string) bool {
	literal, ok := literalWord(text)
	return ok && strings.HasPrefix(literal, "/etc/apt/sources.list")
}

// commandName returns the literal name of a command, without its directory.
func commandName(command shellCommand) string {
	if len(command.words) == 0 {
		return ""
	}
	name, ok := literalWord(command.words[0].text)
	if !ok {
		return ""
	}
	return path.Base(name)
}

// pipelineSourceText returns the text the `echo` or `printf` of a pipeline
// writes, with the known substitutions resolved.
func pipelineSourceText(pipeline shellPipeline, resolve substitutionResolver) (string, bool) {
	var texts []string
	for _, command := range pipeline {
		var (
			text string
			ok   bool
		)
		switch commandName(command) {
		case "echo":
			text, ok = echoText(command, resolve)
		case "printf":
			text, ok = printfText(command, resolve)
		case "tee":
			continue
		default:
			return "", false
		}
		if !ok {
			return "", false
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "\n"), len(texts) > 0
}

// echoText returns what an echo prints. Backslash escapes are refused unless
// `-e` asks for them, because whether the shell interprets them depends on
// which shell it is.
func echoText(command shellCommand, resolve substitutionResolver) (string, bool) {
	var (
		parts      []string
		interprets bool
	)
	for index, word := range command.words[1:] {
		if index == len(parts) && strings.HasPrefix(word.text, "-") && strings.Trim(word.text, "-neE") == "" {
			interprets = interprets || strings.Contains(word.text, "e")
			continue
		}
		value, ok := expandWord(word.text, resolve)
		if !ok {
			return "", false
		}
		parts = append(parts, value)
	}
	text := strings.Join(parts, " ")
	if strings.Contains(text, `\`) {
		if !interprets {
			return "", false
		}
		return unescapePrintf(text)
	}
	return text, true
}

// printfText returns what a printf prints for a format holding only `%s`.
func printfText(command shellCommand, resolve substitutionResolver) (string, bool) {
	if len(command.words) < 2 { //nolint:mnd // printf and its format
		return "", false
	}
	values := make([]string, 0, len(command.words)-1)
	for _, word := range command.words[1:] {
		value, ok := expandWord(word.text, resolve)
		if !ok {
			return "", false
		}
		values = append(values, value)
	}

	format, args := values[0], values[1:]
	var out strings.Builder
	for index := 0; index < len(format); index++ {
		if format[index] != '%' {
			out.WriteByte(format[index])
			continue
		}
		if index+1 >= len(format) || format[index+1] != 's' || len(args) == 0 {
			return "", false
		}
		out.WriteString(args[0])
		args = args[1:]
		index++
	}
	if len(args) > 0 {
		return "", false
	}
	return unescapePrintf(out.String())
}

// unescapePrintf interprets the escapes a source line can carry.
func unescapePrintf(text string) (string, bool) {
	var out strings.Builder
	for index := 0; index < len(text); index++ {
		if text[index] != '\\' {
			out.WriteByte(text[index])
			continue
		}
		if index+1 >= len(text) {
			return "", false
		}
		index++
		switch text[index] {
		case 'n':
			out.WriteByte('\n')
		case 't':
			out.WriteByte('\t')
		case '\\':
			out.WriteByte('\\')
		default:
			return "", false
		}
	}
	return out.String(), true
}

// readInstall reads the pins of one command when it is an apt install.
func (s *aptScanner) readInstall(instruction *dockerInstruction, command shellCommand, stage *aptStage, order int) {
	packages, reason, isInstall := aptInstallArguments(command)
	if !isInstall {
		return
	}
	for _, word := range packages {
		if !strings.Contains(word.text, "=") {
			continue
		}
		line := s.index.lineOf(instruction.offsets[word.start])
		if reason != "" {
			s.skip(line, word.text, reason)
			continue
		}
		s.readPin(instruction, word, line, stage, order)
	}
}

// aptInstallArguments returns the package arguments of an `apt-get install` or
// `apt install`, and the reason its pins cannot be attributed, if any.
func aptInstallArguments(command shellCommand) ([]shellWord, string, bool) {
	words := command.words
	for len(words) > 0 {
		literal, _ := literalWord(words[0].text)
		if literal != "sudo" && literal != "env" && !envAssignmentPattern.MatchString(words[0].text) {
			break
		}
		words = words[1:]
	}
	if len(words) == 0 {
		return nil, "", false
	}
	if name, _ := literalWord(words[0].text); path.Base(name) != "apt-get" && path.Base(name) != "apt" {
		return nil, "", false
	}

	var (
		packages   []shellWord
		subcommand string
		reason     string
	)
	for index := 1; index < len(words); index++ {
		text := words[index].text
		switch {
		case text == "-o" || text == "-c" || text == "--option" || text == "--config-file":
			index++
		case isReleaseOrArchOption(text):
			reason = "the install selects a target release or architecture"
		case strings.HasPrefix(text, "-"):
		case subcommand == "":
			subcommand = text
		default:
			packages = append(packages, words[index])
		}
	}
	if subcommand != "install" {
		return nil, "", false
	}
	return packages, reason, true
}

func isReleaseOrArchOption(text string) bool {
	for _, option := range []string{"-t", "--target-release", "--default-release", "-a", "--host-architecture"} {
		if text == option || strings.HasPrefix(text, option+"=") {
			return true
		}
	}
	return strings.HasPrefix(text, "-t") && !strings.HasPrefix(text, "--")
}

// readPin reads one `package=version` argument.
func (s *aptScanner) readPin(
	instruction *dockerInstruction, word shellWord, line int, stage *aptStage, order int,
) {
	if strings.ContainsAny(word.text, "\"'\\") {
		s.skip(line, word.text, "the package argument is quoted")
		return
	}
	name, version, _ := strings.Cut(word.text, "=")
	switch {
	case strings.Contains(name, ":"):
		s.skip(line, name, "the package is qualified with an architecture")
		return
	case !packageNamePattern.MatchString(name):
		s.skip(line, name, "the package name is not literal")
		return
	}

	pin := aptPin{pkg: name, filePath: s.filePath, line: line, stage: stage.snapshot()}
	pin.holdAll, pin.holdMajor = s.holdsAt(line)

	if match := argReferencePattern.FindStringSubmatch(version); match != nil {
		s.readArgPin(pin, match[1]+match[2], order)
		return
	}

	_, valid := parseDebVersion(version)
	start, end, contiguous := instruction.fileSpan(word.start+len(name)+1, word.end)
	if !literalVersionPattern.MatchString(version) || !valid || !contiguous {
		s.skip(line, name, "the version `"+version+"` is not a literal Debian version")
		return
	}
	pin.current, pin.start, pin.end = version, start, end
	s.pins = append(s.pins, pin)
}

// readArgPin reads a pin whose version is an ARG, attributing it to the
// declaration whose default the build would use.
func (s *aptScanner) readArgPin(pin aptPin, name string, order int) {
	declaration, found := s.argInScope(name, len(s.stages)-1, order)
	if !found {
		s.skip(pin.line, pin.pkg, "the ARG "+name+" has no default in scope")
		return
	}
	if !declaration.literal {
		s.skip(pin.line, pin.pkg, "the ARG "+name+" default is not a literal version")
		return
	}
	if _, valid := parseDebVersion(declaration.value); !valid {
		s.skip(pin.line, pin.pkg, "the ARG "+name+" default is not a Debian version")
		return
	}

	holdAll, holdMajor := s.holdsAt(declaration.line)
	pin.holdAll, pin.holdMajor = pin.holdAll || holdAll, pin.holdMajor || holdMajor
	pin.current, pin.start, pin.end, pin.argName = declaration.value, declaration.start, declaration.end, name
	s.pins = append(s.pins, pin)
}

// argInScope finds the declaration whose default an ARG has in a stage: the
// stage's latest declaration before the use, or, when that one has no default,
// the global declaration before the first FROM.
func (s *aptScanner) argInScope(name string, stage, order int) (argDeclaration, bool) {
	var local, global *argDeclaration
	for index := range s.args {
		declaration := &s.args[index]
		if declaration.name != name || declaration.order >= order {
			continue
		}
		switch declaration.stage {
		case stage:
			local = declaration
		case -1:
			global = declaration
		}
	}
	switch {
	case local == nil:
		return argDeclaration{}, false
	case local.hasDefault:
		return *local, true
	case global != nil && global.hasDefault:
		return *global, true
	default:
		return argDeclaration{}, false
	}
}

// checkArgUses drops the ARG pins whose ARG is also used for anything else:
// rewriting its default would change that use too. Every use must be a pin of
// the same package.
func (s *aptScanner) checkArgUses() {
	kept := make([]aptPin, 0, len(s.pins))
	for _, pin := range s.pins {
		if pin.argName == "" {
			kept = append(kept, pin)
			continue
		}
		if reason := s.argUseConflict(pin); reason != "" {
			s.skip(pin.line, pin.pkg, reason)
			continue
		}
		kept = append(kept, pin)
	}
	s.pins = kept
}

func (s *aptScanner) argUseConflict(pin aptPin) string {
	pinUses := 0
	for _, other := range s.pins {
		if other.argName != pin.argName {
			continue
		}
		if other.pkg != pin.pkg || other.start != pin.start {
			return "the ARG " + pin.argName + " is shared with another pin"
		}
		pinUses++
	}

	quoted := regexp.QuoteMeta(pin.argName)
	uses := regexp.MustCompile(`\$(?:\{` + quoted + `|` + quoted + `)(?:[^A-Za-z0-9_]|$)`)
	if len(uses.FindAllStringIndex(s.expansionText.String(), -1)) != pinUses {
		return "the ARG " + pin.argName + " is used for more than this pin"
	}
	return ""
}

// holdsAt reads the hold markers of a line: on the line itself, or in the
// comment lines directly above it.
func (s *aptScanner) holdsAt(line int) (bool, bool) {
	var holdAll, holdMajor bool
	check := func(text string) {
		for _, match := range holdMarkerPattern.FindAllStringSubmatch(text, -1) {
			if match[1] == "" {
				holdAll = true
			} else {
				holdMajor = true
			}
		}
	}
	if line >= 1 && line <= len(s.lines) {
		check(s.lines[line-1].text)
	}
	for above := line - 1; above >= 1 && above <= len(s.lines) && isCommentLine(s.lines[above-1].text); above-- {
		check(s.lines[above-1].text)
	}
	return holdAll, holdMajor
}
