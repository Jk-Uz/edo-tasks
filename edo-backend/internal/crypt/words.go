package crypt

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Word beginnings of these lengths are indexed (D18): "shartnoma" gives sha, shar, …,
// shartnoma. A word shorter than minPiece is indexed as it is.
const (
	minPiece = 3
	maxPiece = 20
)

var imgMarker = regexp.MustCompile(`\[\[img:\d+\]\]`)

// Uzbek (and Russian) Cyrillic to Uzbek Latin, so a query in either alphabet finds a
// text in either. Apostrophes are dropped afterwards (see normalise), so oʻ, gʻ and the
// tutuq belgisi need no letter of their own.
var cyrillic = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'ғ': "g", 'д': "d", 'е': "e", 'ё': "yo",
	'ж': "j", 'з': "z", 'и': "i", 'й': "y", 'к': "k", 'қ': "q", 'л': "l", 'м': "m",
	'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ў': "o",
	'ф': "f", 'х': "x", 'ҳ': "h", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "",
	'ы': "i", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
}

// apostrophes in their spellings: ' ‘ ’ ʻ ʼ ` ´
func isApostrophe(r rune) bool {
	switch r {
	case '\'', '‘', '’', 'ʻ', 'ʼ', '`', '´':
		return true
	}
	return false
}

// normalise turns a text into its searchable words: NFKC, lower case, image markers
// dropped, Cyrillic transliterated, apostrophes removed, split on anything that is not a
// letter or a digit and between letters and digits.
func normalise(text string) []string {
	text = imgMarker.ReplaceAllString(text, " ")
	text = strings.ToLower(norm.NFKC.String(text))
	var words []string
	var b strings.Builder
	digits := false // the current word is a run of digits
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	// Letters and digits make separate words where they meet: №45-B (NFKC: No45-B) gives
	// no, 45 and b, so a number is found by its digits alone.
	letter := func(s string) {
		if digits {
			flush()
		}
		digits = false
		b.WriteString(s)
	}
	for _, r := range text {
		switch {
		case isApostrophe(r):
			// inside a word: oʻzbek, ma'lumot — dropped, the word goes on
		case r == 'е' && (b.Len() == 0 || digits):
			letter("ye") // word-initial е is ye in Latin: ер → yer
		case cyrillic[r] != "" || r == 'ъ' || r == 'ь':
			letter(cyrillic[r])
		case unicode.IsDigit(r):
			if !digits {
				flush()
			}
			digits = true
			b.WriteRune(r)
		case unicode.IsLetter(r):
			letter(string(r))
		default:
			flush()
			digits = false
		}
	}
	flush()
	return words
}

// cut returns the first n runes of s.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// Words returns the search tokens of the given texts, for task.search_words: every
// beginning of every word, 3 to 20 characters long, as a keyed hash (D18).
func (v *Vault) Words(texts ...string) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, t := range texts {
		for _, w := range normalise(t) {
			runes := []rune(w)
			if len(runes) < minPiece {
				if tok := v.wordToken(w); !seen[tok] {
					seen[tok] = true
					out = append(out, tok)
				}
				continue
			}
			for n := minPiece; n <= min(len(runes), maxPiece); n++ {
				if tok := v.wordToken(string(runes[:n])); !seen[tok] {
					seen[tok] = true
					out = append(out, tok)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// Query returns the tokens a search box text must all match: one per word, cut to 20
// characters. Empty when the text has no word.
func (v *Vault) Query(q string) []int64 {
	out := []int64{}
	for _, w := range normalise(q) {
		tok := v.wordToken(cut(w, maxPiece))
		if !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	return out
}
