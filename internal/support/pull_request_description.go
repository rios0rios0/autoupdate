package support

import (
	"fmt"
	"strings"
	"unicode/utf16"

	logger "github.com/sirupsen/logrus"
)

// descriptionLimit is the most a provider accepts in a pull request description, and the
// words the cut description's closing note names that limit with.
type descriptionLimit struct {
	// budget is the length the description is cut to, in UTF-16 code units, the notice
	// included. It stays below the provider's limit by a margin.
	budget int
	// label names the limit in the notice that ends a cut description.
	label string
}

// pullRequestDescriptionLimits holds the providers whose limit a generated description can
// reach. Azure DevOps rejects a description over 4,000 characters, and the request that
// creates the pull request fails with it. Its API is .NET, whose strings count UTF-16 code
// units; a length in UTF-16 code units is never smaller than one in characters, so the
// budget holds under either count. GitHub (65,536) and GitLab (1,000,000) are not listed:
// no generated description comes near them.
//
// azureDevOpsDescriptionBudget leaves a margin of 100 under Azure DevOps' 4,000.
const azureDevOpsDescriptionBudget = 3900

//nolint:gochecknoglobals // a read-only lookup table, in the shape of the Mapper pattern
var pullRequestDescriptionLimits = map[string]descriptionLimit{
	ProviderAzureDevOps: {budget: azureDevOpsDescriptionBudget, label: "Azure DevOps' 4,000-character limit"},
}

// FitPullRequestDescription returns description cut to the limit of the provider named
// providerName, or description unchanged when that provider has no limit or it fits. The
// cut keeps whole lines only, so a table row, a link or a code span is never split, closes
// no code block half-way and leaves no table header without its rows, and it ends with a
// note saying how much was left out.
func FitPullRequestDescription(providerName, description string) string {
	limit, ok := pullRequestDescriptionLimits[providerName]
	if !ok || utf16Length(description) <= limit.budget {
		return description
	}

	lines := strings.Split(description, "\n")
	kept := linesWithinBudget(lines, limit)
	kept = backOffUnclosedFence(lines, kept)
	kept = backOffDanglingStructure(lines, kept)

	cut := strings.Join(lines[:kept], "\n") + truncationNotice(lines[kept:], limit)
	logger.Warnf(
		"[autoupdate] Cut the pull request description from %d to %d characters to fit %s",
		utf16Length(description), utf16Length(cut), limit.label,
	)
	return cut
}

// linesWithinBudget returns how many leading lines fit in the budget together with the
// notice that says the others were left out.
func linesWithinBudget(lines []string, limit descriptionLimit) int {
	length := 0
	kept := 0
	for i, line := range lines {
		lineLength := utf16Length(line)
		if i > 0 {
			lineLength++ // the line break before it
		}
		if length+lineLength+utf16Length(truncationNotice(lines[i+1:], limit)) > limit.budget {
			break
		}
		length += lineLength
		kept = i + 1
	}
	return kept
}

// backOffUnclosedFence moves the cut before the opening fence of a code block the kept
// lines leave open, so the description does not end inside it.
func backOffUnclosedFence(lines []string, kept int) int {
	lastOpening := -1
	open := false
	for i := range kept {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
			open = !open
			if open {
				lastOpening = i
			}
		}
	}
	if open {
		return lastOpening
	}
	return kept
}

// backOffDanglingStructure drops what would end the kept lines with nothing under it: blank
// lines, a heading, and a table header or separator whose rows were all left out.
func backOffDanglingStructure(lines []string, kept int) int {
	for kept > 0 {
		last := strings.TrimSpace(lines[kept-1])
		switch {
		case last == "", strings.HasPrefix(last, "#"), isTableSeparator(last):
			kept--
		case strings.HasPrefix(last, "|") && kept < len(lines) &&
			isTableSeparator(strings.TrimSpace(lines[kept])):
			kept-- // the header of a table whose separator was cut away
		default:
			return kept
		}
	}
	return kept
}

// truncationNotice is the note that ends a cut description: how many lines were left out,
// how many of those were list or table entries, and where every change can still be seen.
func truncationNotice(omitted []string, limit descriptionLimit) string {
	entries := 0
	for _, line := range omitted {
		if isEntry(strings.TrimSpace(line)) {
			entries++
		}
	}
	return fmt.Sprintf(
		"\n\n---\n\n_This description was cut to fit %s: %d more lines were left out, "+
			"%d of them list or table entries. The pull request's changed files show every update._",
		limit.label, len(omitted), entries,
	)
}

// isEntry tells whether a trimmed line is a list item or a table row other than a separator.
func isEntry(line string) bool {
	if strings.HasPrefix(line, "|") {
		return !isTableSeparator(line)
	}
	return strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ")
}

// isTableSeparator tells whether a trimmed line is the separator under a table's header.
func isTableSeparator(line string) bool {
	return strings.HasPrefix(line, "|") && strings.Trim(line, "|-: ") == ""
}

// utf16Length is the length of text in UTF-16 code units, what a .NET string counts.
func utf16Length(text string) int {
	length := 0
	for _, r := range text {
		length += utf16.RuneLen(r)
	}
	return length
}
