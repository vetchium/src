package articletext

import "unicode"

// wordsPerMinute is the reading speed of ART-RD-004.
const wordsPerMinute = 200

// halfWord reports a letter of a script that does not separate its words. Each
// counts as half a word. The two prolonged sound marks are letters of no one
// script, written inside Katakana words.
func halfWord(r rune) bool {
	return unicode.IsLetter(r) &&
		(unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana,
			unicode.Thai) || r == '\u30fc' || r == '\uff70')
}

// ReadingMinutes is the word count of body divided by 200, rounded up, at
// least 1 (ART-RD-004). A word is a run between spaces that holds a letter or
// a digit, so Markdown punctuation alone counts nothing.
func ReadingMinutes(body string) int32 {
	halves, inWord := 0, false
	for _, r := range body {
		switch {
		case halfWord(r):
			halves++
			inWord = false
		case unicode.IsSpace(r):
			inWord = false
		case !inWord && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			halves += 2
			inWord = true
		}
	}
	perMinute := 2 * wordsPerMinute
	return int32(max(1, (halves+perMinute-1)/perMinute))
}
