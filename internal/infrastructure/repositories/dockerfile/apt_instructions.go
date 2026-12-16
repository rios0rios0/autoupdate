package dockerfile

import (
	"regexp"
	"sort"
	"strings"
)

// dockerInstruction is one Dockerfile instruction with its continuation lines
// joined the way Docker joins them: the escape character and the line break
// are removed, and comment lines inside the continuation are dropped.
//
// offsets maps every byte of body back to its offset in the file, which is what
// lets a rewrite touch only the characters of one version.
type dockerInstruction struct {
	keyword string
	body    string
	offsets []int
	line    int

	// heredoc is the text of the here-documents an instruction carries, and
	// isHeredoc reports that it carries any. Their content is not shell this
	// package reads, so it is only searched for what would make a pin
	// unattributable.
	heredoc   string
	isHeredoc bool
}

// physicalLine is one line of the file and the offset it starts at.
type physicalLine struct {
	text  string
	start int
}

var (
	// escapeDirectivePattern matches the parser directive that changes the
	// escape character. Only the default backslash is read.
	escapeDirectivePattern = regexp.MustCompile(`(?i)^#\s*escape\s*=\s*(\S)`)

	// heredocPattern matches a here-document opener and captures its delimiter,
	// and whether it is the `<<-` form that strips leading tabs.
	heredocPattern = regexp.MustCompile(`(?:^|[^<])<<(-?)\s*["']?([A-Za-z_][A-Za-z0-9_]*)["']?`)
)

// splitPhysicalLines splits content into lines without their line breaks.
func splitPhysicalLines(content string) []physicalLine {
	var lines []physicalLine
	start := 0
	for start <= len(content) {
		end := strings.IndexByte(content[start:], '\n')
		if end < 0 {
			if start < len(content) {
				lines = append(lines, physicalLine{text: content[start:], start: start})
			}
			break
		}
		lines = append(lines, physicalLine{text: strings.TrimSuffix(content[start:start+end], "\r"), start: start})
		start += end + 1
	}
	return lines
}

// isCommentLine reports whether a line is a Dockerfile comment.
func isCommentLine(text string) bool {
	return strings.HasPrefix(strings.TrimLeft(text, " \t"), "#")
}

// parseInstructions reads content into instructions. It reports false when the
// file changes the escape character, which this reader does not follow.
func parseInstructions(content string) ([]dockerInstruction, bool) {
	lines := splitPhysicalLines(content)
	var instructions []dockerInstruction

	for index := 0; index < len(lines); index++ {
		text := lines[index].text
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			continue
		}
		if isCommentLine(text) {
			if len(instructions) == 0 {
				if match := escapeDirectivePattern.FindStringSubmatch(trimmed); match != nil && match[1] != `\` {
					return nil, false
				}
			}
			continue
		}

		instruction, next := readInstruction(lines, index)
		instructions = append(instructions, instruction)
		index = next
	}

	return instructions, true
}

// readInstruction reads the instruction starting at lines[first] and returns it
// with the index of its last line.
func readInstruction(lines []physicalLine, first int) (dockerInstruction, int) {
	line := lines[first]
	leading := len(line.text) - len(strings.TrimLeft(line.text, " \t"))
	rest := line.text[leading:]
	keywordEnd := strings.IndexAny(rest, " \t")
	if keywordEnd < 0 {
		keywordEnd = len(rest)
	}

	instruction := dockerInstruction{keyword: strings.ToUpper(rest[:keywordEnd]), line: first + 1}
	bodyStart := leading + keywordEnd
	for bodyStart < len(line.text) && (line.text[bodyStart] == ' ' || line.text[bodyStart] == '\t') {
		bodyStart++
	}

	index := first
	text, start := line.text[bodyStart:], line.start+bodyStart
	for {
		part, continues := continuationPart(text)
		instruction.appendPart(part, start)
		if !continues {
			break
		}
		index = nextContentLine(lines, index)
		if index >= len(lines) {
			break
		}
		text, start = lines[index].text, lines[index].start
	}

	if match := heredocPattern.FindAllStringSubmatch(instruction.body, -1); match != nil {
		instruction.isHeredoc = true
		index = instruction.readHeredocs(lines, index, match)
	}

	return instruction, index
}

// continuationPart strips the trailing escape of a continued line.
func continuationPart(text string) (string, bool) {
	trimmed := strings.TrimRight(text, " \t")
	if strings.HasSuffix(trimmed, `\`) {
		return trimmed[:len(trimmed)-1], true
	}
	return text, false
}

// nextContentLine skips the comment and empty lines Docker drops inside a
// continuation and returns the index of the next line that carries text.
func nextContentLine(lines []physicalLine, index int) int {
	for index++; index < len(lines); index++ {
		text := lines[index].text
		if strings.TrimSpace(text) != "" && !isCommentLine(text) {
			return index
		}
	}
	return index
}

// appendPart appends one physical line's part to the body, remembering where
// each byte came from.
func (i *dockerInstruction) appendPart(part string, start int) {
	i.body += part
	for offset := range len(part) {
		i.offsets = append(i.offsets, start+offset)
	}
}

// readHeredocs consumes the here-document bodies that follow the instruction's
// last line and returns the index of the line closing the last one.
func (i *dockerInstruction) readHeredocs(lines []physicalLine, index int, openers [][]string) int {
	var body strings.Builder
	for _, opener := range openers {
		stripTabs, delimiter := opener[1] == "-", opener[2]
		for index++; index < len(lines); index++ {
			text := lines[index].text
			if stripTabs {
				text = strings.TrimLeft(text, "\t")
			}
			if text == delimiter {
				break
			}
			body.WriteString(lines[index].text)
			body.WriteByte('\n')
		}
	}
	i.heredoc = body.String()
	return index
}

// fileSpan converts a body range to the file range it was read from, reporting
// false when the range crosses a line continuation and so is not one run of
// bytes in the file.
func (i *dockerInstruction) fileSpan(start, end int) (int, int, bool) {
	if start < 0 || end > len(i.offsets) || start >= end {
		return 0, 0, false
	}
	fileStart, fileEnd := i.offsets[start], i.offsets[end-1]+1
	if fileEnd-fileStart != end-start {
		return 0, 0, false
	}
	return fileStart, fileEnd, true
}

// lineIndex finds the 1-based line of a file offset.
type lineIndex []int

func newLineIndex(content string) lineIndex {
	starts := lineIndex{0}
	for offset, char := range content {
		if char == '\n' {
			starts = append(starts, offset+1)
		}
	}
	return starts
}

func (l lineIndex) lineOf(offset int) int {
	return sort.Search(len(l), func(index int) bool { return l[index] > offset })
}
