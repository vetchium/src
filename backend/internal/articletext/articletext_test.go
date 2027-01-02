package articletext

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExcerpt(t *testing.T) {
	t.Parallel()
	words := strings.Repeat("word ", 400)
	paragraph := strings.Repeat("a", 600)
	tests := []struct {
		name      string
		body      string
		want      string
		truncated bool
	}{
		{name: "empty", body: "", want: ""},
		{name: "short stays whole", body: "# Title\n\ntext\n", want: "# Title\n\ntext\n"},
		{
			name: "cut after the last complete block",
			body: paragraph + "\n\n" + paragraph, want: paragraph, truncated: true,
		},
		{
			name: "no blank line",
			body: words, want: strings.TrimSpace(strings.Repeat("word ", 200)),
			truncated: true,
		},
		{
			name: "a fence over the cut is left out",
			body: "intro\n```go\n" + strings.Repeat("x := 1\n\n", 200) + "```\n",
			want: "intro", truncated: true,
		},
		{
			name: "a math block over the cut is left out",
			body: "intro\n\n$$\n" + strings.Repeat("x = 1\n\n", 200) + "$$\n",
			want: "intro", truncated: true,
		},
		{
			name: "a fence that fits ends a block",
			body: "```\n\ncode\n\n```\n" + strings.Repeat("y", 2000),
			want: "```\n\ncode\n\n```", truncated: true,
		},
		{
			name: "leading blank lines",
			body: "\n\n\nfirst\n\n" + strings.Repeat("z", 2000),
			want: "first", truncated: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, truncated := Excerpt(test.body)
			if got != test.want || truncated != test.truncated {
				t.Errorf("Excerpt = %q, %v; want %q, %v",
					got, truncated, test.want, test.truncated)
			}
		})
	}
}

func TestExcerptCutsALongFirstBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body, suffix string
		length             int
	}{
		{"open fence is closed", "```\n" + strings.Repeat("word ", 400), "word\n```", 0},
		{"open tilde fence", "~~~~\n" + strings.Repeat("word ", 400), "word\n~~~~", 0},
		{"open math is closed", "$$\n" + strings.Repeat("x + ", 600), "\n$$", 0},
		{"quoted fence", "> ```\n> " + strings.Repeat("word ", 400), "\n```", 0},
		{"CJK", strings.Repeat("漢", 3000), "漢", 1000},
		{"emoji at the cut", strings.Repeat("a", 999) + "👍🏽" + strings.Repeat("b", 10), "a", 999},
		{
			"joined emoji at the cut",
			strings.Repeat("a", 998) + "👩\u200d💻" + strings.Repeat("b", 10), "a", 998,
		},
		{"200,000 code points", strings.Repeat("😀", 200_000), "😀", 1000},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, truncated := Excerpt(test.body)
			n := utf8.RuneCountInString(got)
			if !truncated || n > 1000 || !utf8.ValidString(got) ||
				!strings.HasSuffix(got, test.suffix) ||
				(test.length != 0 && n != test.length) {
				t.Errorf("Excerpt: %d code points, truncated %v, end %q",
					n, truncated, got[max(0, len(got)-20):])
			}
		})
	}
}

func TestReadingMinutes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
		want int32
	}{
		{"empty", "", 1},
		{"one word", "word", 1},
		{"200 words", strings.Repeat("word ", 200), 1},
		{"201 words", strings.Repeat("word ", 201), 2},
		{"punctuation is no word", strings.Repeat("# - ** | ", 500), 1},
		{"400 Han letters are 200 words", strings.Repeat("漢", 400), 1},
		{"401 Han letters", strings.Repeat("漢", 401), 2},
		{"kana with a long vowel", strings.Repeat("コー", 201), 2},
		{"Thai marks count nothing", strings.Repeat("กิ", 400), 1},
		{"mixed", strings.Repeat("word ", 200) + "漢", 2},
		{"200,000 code points", strings.Repeat("a ", 100_000), 500},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := ReadingMinutes(test.body); got != test.want {
				t.Errorf("ReadingMinutes = %d, want %d", got, test.want)
			}
		})
	}
}
