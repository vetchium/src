// Package articletext derives what a version of an Article stores besides its
// Markdown source (agent-guides/articles.md, "Reads"). Both functions read the
// text once.
package articletext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
)

// blockState follows the two blocks that an excerpt never cuts: a fenced code
// block and a `$$` block.
type blockState struct {
	// fence is the opening run of an open code fence, such as "```".
	fence string
	math  bool
}

func (s blockState) open() bool { return s.fence != "" || s.math }

// closing is what ends the open block, or "".
func (s blockState) closing() string {
	switch {
	case s.fence != "":
		return s.fence
	case s.math:
		return "$$"
	}
	return ""
}

// withoutContainers drops the indentation and the block quote and list markers
// in front of a line, so a fence inside a quote or a list is still found.
func withoutContainers(line string) string {
	for {
		line = strings.TrimLeft(line, " \t")
		switch {
		case strings.HasPrefix(line, ">"):
			line = line[1:]
		case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "* "),
			strings.HasPrefix(line, "+ "):
			line = line[2:]
		default:
			digits := 0
			for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
				digits++
			}
			if digits > 0 && digits+1 < len(line) &&
				(line[digits] == '.' || line[digits] == ')') &&
				line[digits+1] == ' ' {
				line = line[digits+2:]
				continue
			}
			return line
		}
	}
}

// fenceRun is the run of at least three backticks or tildes that starts line.
func fenceRun(line string) string {
	if line == "" || (line[0] != '`' && line[0] != '~') {
		return ""
	}
	n := 1
	for n < len(line) && line[n] == line[0] {
		n++
	}
	if n < 3 {
		return ""
	}
	return line[:n]
}

// after is the state after line. opens and closes report that the line starts
// or ends a protected block.
func (s blockState) after(line string) (next blockState, opens, closes bool) {
	text := strings.TrimRight(withoutContainers(line), " \t\r")
	switch {
	case s.fence != "":
		run := fenceRun(text)
		if run != "" && run[0] == s.fence[0] && len(run) >= len(s.fence) &&
			len(run) == len(text) {
			return blockState{}, false, true
		}
		return s, false, false
	case s.math:
		if strings.HasSuffix(text, "$$") {
			return blockState{}, false, true
		}
		return s, false, false
	}
	if run := fenceRun(text); run != "" &&
		(run[0] == '~' || !strings.Contains(text[len(run):], "`")) {
		return blockState{fence: run}, true, false
	}
	if strings.HasPrefix(text, "$$") {
		if strings.Contains(text[2:], "$$") {
			return blockState{}, true, true
		}
		return blockState{math: true}, true, false
	}
	return s, false, false
}

// Excerpt is the first part of body that a card renders, at most
// articlesspec.ExcerptLength code points, and whether it left anything out
// (ART-RD-003).
func Excerpt(body string) (string, bool) {
	if utf8.RuneCountInString(body) <= articlesspec.ExcerptLength {
		return body, false
	}
	// Blank lines in front mean nothing; indentation of the first line does.
	for {
		line, rest, found := strings.Cut(body, "\n")
		if !found || strings.TrimSpace(line) != "" {
			break
		}
		body = rest
	}

	// end is the byte offset after the last complete block that fits.
	var state blockState
	end, count, offset := 0, 0, 0
	for offset < len(body) && count <= articlesspec.ExcerptLength {
		line, _, _ := strings.Cut(body[offset:], "\n")
		next, opens, closes := state.after(line)
		blank := !state.open() && strings.TrimSpace(line) == ""
		// A block ends before a blank line and before a block that opens.
		if (blank || opens) && count <= articlesspec.ExcerptLength &&
			strings.TrimSpace(body[:offset]) != "" {
			end = offset
		}
		width := utf8.RuneCountInString(line)
		if closes && count+width <= articlesspec.ExcerptLength {
			end = offset + len(line)
		}
		count += width + 1
		offset += len(line) + 1
		state = next
	}
	if end > 0 {
		return strings.TrimRightFunc(body[:end], unicode.IsSpace), true
	}
	return cutBlock(body), true
}

// cutBlock cuts a first block that is longer than the limit at a word
// boundary and closes what it left open.
func cutBlock(body string) string {
	limit := articlesspec.ExcerptLength
	for {
		cut := atWord(body, limit)
		var state blockState
		for line := range strings.SplitSeq(cut, "\n") {
			state, _, _ = state.after(line)
		}
		closing := state.closing()
		if closing == "" {
			return cut
		}
		whole := cut + "\n" + closing
		over := utf8.RuneCountInString(whole) - articlesspec.ExcerptLength
		if over <= 0 {
			return whole
		}
		limit -= over
		if limit <= 0 {
			return ""
		}
	}
}

// atWord is the longest start of body of at most limit code points that ends
// before white space. A text without one, as in Chinese, is cut between two
// characters that do not belong together.
func atWord(body string, limit int) string {
	runes := make([]rune, 0, limit+1)
	for _, r := range body {
		runes = append(runes, r)
		if len(runes) > limit {
			break
		}
	}
	if len(runes) <= limit {
		return body
	}
	for end := limit; end > 0; end-- {
		if unicode.IsSpace(runes[end]) {
			cut := strings.TrimRightFunc(string(runes[:end]), unicode.IsSpace)
			// A space close to the start would leave almost nothing.
			if utf8.RuneCountInString(cut) > limit/2 {
				return cut
			}
			break
		}
	}
	end := limit
	for end > 0 && (joins(runes[end]) || runes[end-1] == zeroWidthJoiner) {
		end--
	}
	return strings.TrimRightFunc(string(runes[:end]), unicode.IsSpace)
}

const zeroWidthJoiner = '\u200d'

// joins reports a code point that extends the one before it: a mark, a
// joiner, or an emoji modifier.
func joins(r rune) bool {
	return unicode.IsMark(r) || r == zeroWidthJoiner ||
		(r >= 0x1f3fb && r <= 0x1f3ff) || (r >= 0xe0020 && r <= 0xe007f)
}
