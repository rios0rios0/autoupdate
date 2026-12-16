package dockerfile

import (
	"strings"
)

// shellWord is one word of a shell command as written, quotes included, with
// its range in the instruction body.
type shellWord struct {
	text       string
	start, end int
}

// shellRedirect is one redirection: its operator and its target word.
type shellRedirect struct {
	operator string
	target   shellWord
}

// shellCommand is one simple command: its words and its redirections.
type shellCommand struct {
	words     []shellWord
	redirects []shellRedirect
}

// shellPipeline is the commands joined by `|`.
type shellPipeline []shellCommand

// shellToken is either a word or an operator.
type shellToken struct {
	word     shellWord
	operator string
}

// splitShell reads a RUN instruction's shell form into pipelines. It is not a
// shell: it knows quoting, `$( )`, `${ }` and backquotes well enough to keep a
// word whole, and the control and redirection operators well enough to tell
// one command from the next. Anything it gets wrong makes a word that matches
// none of the shapes this package acts on.
func splitShell(body string) []shellPipeline {
	var (
		pipelines []shellPipeline
		pipeline  shellPipeline
		command   shellCommand
		redirect  string
	)

	flushCommand := func() {
		if len(command.words) > 0 || len(command.redirects) > 0 {
			pipeline = append(pipeline, command)
		}
		command, redirect = shellCommand{}, ""
	}
	flushPipeline := func() {
		flushCommand()
		if len(pipeline) > 0 {
			pipelines = append(pipelines, pipeline)
		}
		pipeline = nil
	}

	for _, token := range tokenizeShell(body) {
		switch {
		case token.operator == "|":
			flushCommand()
		case isRedirectOperator(token.operator):
			redirect = token.operator
		case token.operator != "":
			flushPipeline()
		case redirect != "":
			command.redirects = append(command.redirects, shellRedirect{operator: redirect, target: token.word})
			redirect = ""
		default:
			command.words = append(command.words, token.word)
		}
	}
	flushPipeline()

	return pipelines
}

func isRedirectOperator(operator string) bool {
	return strings.ContainsAny(operator, "<>")
}

// tokenizeShell splits a shell command line into words and operators.
func tokenizeShell(body string) []shellToken {
	var tokens []shellToken
	index := 0
	for index < len(body) {
		char := body[index]
		switch {
		case char == ' ' || char == '\t' || char == '\n' || char == '\r':
			index++
		case strings.IndexByte(";&|()<>", char) >= 0:
			operator := readOperator(body, index)
			tokens = dropFileDescriptor(tokens, index, operator)
			tokens = append(tokens, shellToken{operator: operator})
			index += len(operator)
		default:
			end := readWordEnd(body, index)
			tokens = append(tokens, shellToken{word: shellWord{text: body[index:end], start: index, end: end}})
			index = end
		}
	}
	return tokens
}

// readOperator reads the longest operator at index.
func readOperator(body string, index int) string {
	for _, operator := range []string{"&&", "||", ">>", ">&", "&>", "<<", ";", "&", "|", "(", ")", "<", ">"} {
		if strings.HasPrefix(body[index:], operator) {
			return operator
		}
	}
	return body[index : index+1]
}

// dropFileDescriptor removes the file-descriptor number written against a
// redirection (`2>/dev/null`), which is not an argument of the command.
func dropFileDescriptor(tokens []shellToken, index int, operator string) []shellToken {
	if !isRedirectOperator(operator) || len(tokens) == 0 {
		return tokens
	}
	last := tokens[len(tokens)-1]
	if last.operator != "" || last.word.end != index || strings.Trim(last.word.text, "0123456789") != "" {
		return tokens
	}
	return tokens[:len(tokens)-1]
}

// readWordEnd returns the end of the word starting at index.
func readWordEnd(body string, index int) int {
	for index < len(body) {
		char := body[index]
		switch {
		case char == ' ' || char == '\t' || char == '\n' || char == '\r' || strings.IndexByte(";&|()<>", char) >= 0:
			return index
		case char == '\\':
			index += 2
		case char == '\'':
			index = skipSingleQuoted(body, index)
		case char == '"':
			index = skipDoubleQuoted(body, index)
		case char == '`':
			index = skipBackquoted(body, index)
		case char == '$' && index+1 < len(body) && (body[index+1] == '(' || body[index+1] == '{'):
			index = skipSubstitution(body, index)
		default:
			index++
		}
	}
	return min(index, len(body))
}

// skipSingleQuoted returns the index after the single-quoted string at index.
func skipSingleQuoted(body string, index int) int {
	end := strings.IndexByte(body[index+1:], '\'')
	if end < 0 {
		return len(body)
	}
	return index + 1 + end + 1
}

// skipDoubleQuoted returns the index after the double-quoted string at index.
func skipDoubleQuoted(body string, index int) int {
	for index++; index < len(body); {
		switch {
		case body[index] == '\\':
			index += 2
		case body[index] == '"':
			return index + 1
		case body[index] == '$' && index+1 < len(body) && (body[index+1] == '(' || body[index+1] == '{'):
			index = skipSubstitution(body, index)
		case body[index] == '`':
			index = skipBackquoted(body, index)
		default:
			index++
		}
	}
	return len(body)
}

// skipBackquoted returns the index after the backquoted command at index.
func skipBackquoted(body string, index int) int {
	for index++; index < len(body); index++ {
		switch body[index] {
		case '\\':
			index++
		case '`':
			return index + 1
		}
	}
	return len(body)
}

// skipSubstitution returns the index after the `$( )` or `${ }` at index,
// following nested brackets and the quotes inside them.
func skipSubstitution(body string, index int) int {
	open := body[index+1]
	closing := byte(')')
	if open == '{' {
		closing = '}'
	}
	depth := 0
	for index++; index < len(body); {
		switch char := body[index]; char {
		case '\\':
			index += 2
		case '\'':
			index = skipSingleQuoted(body, index)
		case '"':
			index = skipDoubleQuoted(body, index)
		case open:
			depth++
			index++
		case closing:
			depth--
			index++
			if depth == 0 {
				return index
			}
		default:
			index++
		}
	}
	return len(body)
}

// literalWord returns the text a word stands for when it holds no expansion:
// its quotes removed and its escapes resolved. It reports false for a word
// carrying a `$` or a backquote, whose value only the shell knows.
func literalWord(text string) (string, bool) {
	return expandWord(text, nil)
}

// substitutionResolver returns the value of a command substitution, given the
// command inside `$( )`, or false when it is not one whose value is certain.
type substitutionResolver func(command string) (string, bool)

// expandWord is literalWord that also replaces the command substitutions
// resolve knows. Any other expansion makes the word's value unknown.
func expandWord(text string, resolve substitutionResolver) (string, bool) {
	var out strings.Builder
	for index := 0; index < len(text); index++ {
		switch char := text[index]; char {
		case '$':
			value, next, ok := expandSubstitution(text, index, resolve)
			if !ok {
				return "", false
			}
			out.WriteString(value)
			index = next
		case '`':
			return "", false
		case '\\':
			if index+1 < len(text) {
				index++
				out.WriteByte(text[index])
			}
		case '\'':
			end := strings.IndexByte(text[index+1:], '\'')
			if end < 0 {
				return "", false
			}
			out.WriteString(text[index+1 : index+1+end])
			index += end + 1
		case '"':
			inner, next, ok := readDoubleQuoted(text, index, resolve)
			if !ok {
				return "", false
			}
			out.WriteString(inner)
			index = next
		default:
			out.WriteByte(char)
		}
	}
	return out.String(), true
}

// expandSubstitution resolves the `$( )` at index and returns its value and
// the index of its closing parenthesis.
func expandSubstitution(text string, index int, resolve substitutionResolver) (string, int, bool) {
	if resolve == nil || index+1 >= len(text) || text[index+1] != '(' {
		return "", 0, false
	}
	end := skipSubstitution(text, index)
	if end > len(text) || text[end-1] != ')' {
		return "", 0, false
	}
	value, ok := resolve(text[index+2 : end-1])
	return value, end - 1, ok
}

// readDoubleQuoted reads the double-quoted string at index, returning its text
// and the index of its closing quote.
func readDoubleQuoted(text string, index int, resolve substitutionResolver) (string, int, bool) {
	var out strings.Builder
	for index++; index < len(text); index++ {
		switch char := text[index]; char {
		case '"':
			return out.String(), index, true
		case '$':
			value, next, ok := expandSubstitution(text, index, resolve)
			if !ok {
				return "", 0, false
			}
			out.WriteString(value)
			index = next
		case '`':
			return "", 0, false
		case '\\':
			if index+1 < len(text) && strings.IndexByte("$`\"\\", text[index+1]) >= 0 {
				index++
			}
			out.WriteByte(text[index])
		default:
			out.WriteByte(char)
		}
	}
	return "", 0, false
}
