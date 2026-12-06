// Package suggest finds the known word nearest to a mistyped one, for the
// "did you mean" hints of the command line and the check selector (CLI-02).
package suggest

import "strings"

// MaxEdits is how far a typo may be from a known word and still get a
// suggestion. Two edits catch a swapped pair of letters or a missing one
// without suggesting unrelated words. Words under four letters get one edit,
// since two would turn "zz" into "up".
const MaxEdits = 2

// Distance is the Levenshtein distance between a and b: the fewest
// single-byte insertions, deletions and substitutions that turn a into b.
func Distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// Closest returns the option nearest to word, ignoring case: the fewest
// edits away, if that is close enough (see MaxEdits), else the first option
// that starts with word, if word has at least three letters. Ties go to the
// earlier option.
func Closest(word string, options []string) (string, bool) {
	w := strings.ToLower(word)
	allowed := MaxEdits
	if len(w) < 4 {
		allowed = 1
	}
	best, bestDist := "", allowed+1
	for _, o := range options {
		if d := Distance(w, strings.ToLower(o)); d < bestDist {
			best, bestDist = o, d
		}
	}
	if best != "" {
		return best, true
	}
	if len(w) >= 3 {
		for _, o := range options {
			if strings.HasPrefix(strings.ToLower(o), w) {
				return o, true
			}
		}
	}
	return "", false
}
