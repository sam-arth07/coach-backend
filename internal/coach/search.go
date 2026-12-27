package coach

import (
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Words people add to a search that say nothing about which coach they want.
var fillerWords = map[string]bool{
	"a": true, "an": true, "and": true, "at": true, "for": true, "i": true, "in": true, "me": true, "my": true,
	"near": true, "of": true, "on": true, "or": true, "the": true, "to": true, "with": true, "want": true,
	"best": true, "class": true, "classes": true, "coach": true, "coaches": true, "coaching": true,
	"instructor": true, "learn": true, "learning": true, "lesson": true, "lessons": true, "session": true,
	"sessions": true, "teacher": true, "teachers": true, "trainer": true, "trainers": true, "training": true,
	"tutor": true, "tutors": true,
}

// More than anyone types, and few enough to compare with every coach.
const maxQueryWords = 12

// searchText is what a search looks at.
type searchText struct {
	// headline has the words for who the coach is and what they teach, where
	// those for the place, and prose those of everything else on their page.
	headline, where, prose []string
}

func (t searchText) has(match func(word string) bool) bool {
	return slices.ContainsFunc(slices.Concat(t.headline, t.where, t.prose), match)
}

func searchTextOf(c Coach, categoryNames map[string]string) searchText {
	headline := []string{c.Name}
	if c.Subcategory != nil {
		headline = append(headline, *c.Subcategory)
	}
	for _, id := range c.CategoryIDs {
		headline = append(headline, categoryNames[id])
	}
	prose := append([]string{c.Bio}, c.AudienceTypes...)
	for _, p := range c.Packages {
		prose = append(prose, p.Name)
	}
	where := []string{c.Location}
	if c.DeliveryMode != "IN_PERSON" {
		where = append(where, "online")
	}
	if c.DeliveryMode != "REMOTE" {
		where = append(where, "offline in person")
	}
	return searchText{
		headline: words(strings.Join(headline, " ")),
		where:    words(strings.Join(where, " ")),
		prose:    words(strings.Join(prose, " ")),
	}
}

// search returns the coaches that have the most words of the query, best
// first: those who have them in their name or subject, then by Score. So
// "yoga for back pain" finds a yoga coach who writes about back pain, and
// every yoga coach if none does. A typo is forgiven in a word that no coach
// has, but not in a bio, where "paint" would find "pain".
//
// It runs in Go over all listed coaches for the same reason as the ranking,
// see ListCoachesForRanking.
func search(coaches []Coach, categoryNames map[string]string, query string) []Coach {
	wanted := queryWords(query)
	texts := make([]searchText, len(coaches))
	for i, c := range coaches {
		texts[i] = searchTextOf(c, categoryNames)
	}
	type hit struct {
		coach           Coach
		found, headline int
		score           float64
	}
	matchers := make([]func(word string) bool, len(wanted))
	hasTypo := make([]bool, len(wanted))
	for i, w := range wanted {
		matchers[i] = func(word string) bool { return matches(word, w) }
		if !slices.ContainsFunc(texts, func(t searchText) bool { return t.has(matchers[i]) }) {
			matchers[i] = func(word string) bool { return matchesWithTypo(word, w) }
			hasTypo[i] = true
		}
	}

	best := 0
	hits := make([]hit, 0, len(coaches))
	for i, c := range coaches {
		h := hit{coach: c, score: Score(c, 0)}
		for j, match := range matchers {
			if slices.ContainsFunc(texts[i].headline, match) {
				h.headline++
				h.found++
			} else if slices.ContainsFunc(texts[i].where, match) || !hasTypo[j] && slices.ContainsFunc(texts[i].prose, match) {
				h.found++
			}
		}
		if h.found > 0 || len(wanted) == 0 {
			hits = append(hits, h)
		}
		best = max(best, h.found)
	}
	hits = slices.DeleteFunc(hits, func(h hit) bool { return h.found < best })
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].headline != hits[j].headline {
			return hits[i].headline > hits[j].headline
		}
		return hits[i].score > hits[j].score
	})
	out := make([]Coach, len(hits))
	for i, h := range hits {
		out[i] = h.coach
	}
	return out
}

// queryWords leaves out the fillers. A query of nothing else, such as
// "teacher", has none, and finds everyone.
func queryWords(query string) []string {
	found := slices.DeleteFunc(words(query), func(w string) bool { return fillerWords[w] })
	slices.Sort(found)
	found = slices.Compact(found)
	return found[:min(len(found), maxQueryWords)]
}

var apostrophes = strings.NewReplacer("'", "", "’", "")

// words splits a text into lower-case words. "+" and "#" stay, for C++ and C#.
// "Kid's" becomes "kids", because a lone "s" would match a lot.
func words(text string) []string {
	text = apostrophes.Replace(text)
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) && r != '+' && r != '#'
	})
}

// matches is true for the beginning of a word, since people search while they
// type, and for another form of it.
func matches(word, wanted string) bool {
	return strings.HasPrefix(word, wanted) || stem(word) == stem(wanted)
}

// stem makes swim, swimming and swimmer the same. It only has to be the same
// for forms of one word, not to be a word itself.
func stem(word string) string {
	const shortest = 3
	stemmed := word
	if !strings.HasSuffix(stemmed, "ss") {
		stemmed = cut(stemmed, "s", shortest)
	}
	for _, ending := range []string{"ing", "er", "e"} {
		if short := cut(stemmed, ending, shortest); short != stemmed {
			stemmed = short
			break
		}
	}
	if n := len(stemmed); n > shortest && n < len(word) && stemmed[n-1] == stemmed[n-2] {
		stemmed = stemmed[:n-1]
	}
	return stemmed
}

func cut(word, ending string, shortest int) string {
	if short, ok := strings.CutSuffix(word, ending); ok && len(short) >= shortest {
		return short
	}
	return word
}

// matchesWithTypo allows one wrong, missing, extra or swapped letter in a word
// that is long enough to still be recognised.
func matchesWithTypo(word, wanted string) bool {
	const shortest = 5
	a, b := []rune(word), []rune(wanted)
	if len(b) < shortest {
		return matches(word, wanted)
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) < len(b) {
		return slices.Equal(a[i:], b[i+1:])
	}
	if i == len(a) || slices.Equal(a[i+1:], b[i+1:]) {
		return true
	}
	return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && slices.Equal(a[i+2:], b[i+2:])
}
