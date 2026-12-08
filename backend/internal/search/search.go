// Package search ranks products and shops for short, misspelt queries such as
// "tata tea 500" or "parle g" (roadmap item 15). The same rules are mirrored in
// apps/mobile/src/lib/search.ts so offline search behaves the same.
package search

import (
	"sort"
	"strings"
	"unicode"
)

// Normalize lower-cases, drops punctuation and splits numbers from letters,
// so "Tata Tea-500g" becomes ["tata" "tea" "500" "g"].
func Normalize(s string) []string {
	var b strings.Builder
	var prev rune
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if prev != 0 && (unicode.IsDigit(r) != unicode.IsDigit(prev)) && (unicode.IsLetter(prev) || unicode.IsDigit(prev)) {
				b.WriteRune(' ')
			}
			b.WriteRune(r)
			prev = r
		default:
			b.WriteRune(' ')
			prev = ' '
		}
	}
	return strings.Fields(b.String())
}

// distance is the Damerau-Levenshtein (optimal string alignment) distance.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	n, m := len(ra), len(rb)
	d := make([][]int, n+1)
	for i := range d {
		d[i] = make([]int, m+1)
		d[i][0] = i
	}
	for j := 0; j <= m; j++ {
		d[0][j] = j
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[n][m]
}

func allowedTypos(token string) int {
	switch n := len([]rune(token)); {
	case n >= 7:
		return 2
	case n >= 4:
		return 1
	default:
		return 0
	}
}

func isNumber(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

// fold is a rough phonetic key for Indian spellings of the same word:
// "ashirwad" and "aashirvaad" both become "asirvad".
func fold(s string) string {
	for _, p := range [][2]string{{"aa", "a"}, {"ee", "i"}, {"oo", "u"}, {"ph", "f"}, {"w", "v"}, {"z", "j"}} {
		s = strings.ReplaceAll(s, p[0], p[1])
	}
	var b []rune
	var prev rune
	for _, r := range s {
		if r == 'h' && prev != 0 && !strings.ContainsRune("aeiou", prev) {
			continue // bh, dh, kh, sh... -> b, d, k, s
		}
		if r == prev {
			continue
		}
		b = append(b, r)
		prev = r
	}
	return string(b)
}

// tokenScore: 3 exact, 2 prefix, 1.5 within typo allowance, 1.4 same
// phonetic key, 1.2 typo against a same-length prefix (half-typed words) or a
// one-letter slip in a three-letter word ("tee" for "tea"), 0 no match.
func tokenScore(q, c string) float64 {
	switch {
	case q == c:
		return 3
	case isNumber(q) || isNumber(c):
		if isNumber(q) && isNumber(c) && strings.HasPrefix(c, q) {
			return 2
		}
		return 0
	case len(q) >= 2 && strings.HasPrefix(c, q):
		return 2
	}
	k := allowedTypos(q)
	if k == 0 {
		rq, rc := []rune(q), []rune(c)
		if len(rq) == 3 && len(rc) == 3 && rq[0] == rc[0] && distance(q, c) == 1 {
			return 1.2
		}
		return 0
	}
	if distance(q, c) <= k {
		return 1.5
	}
	if len([]rune(q)) >= 5 && fold(q) == fold(c) {
		return 1.4
	}
	if rc := []rune(c); len(rc) > len([]rune(q)) && distance(q, string(rc[:len([]rune(q))])) <= k {
		return 1.2
	}
	return 0
}

// Score rates how well a query matches one of a record's names (name, short
// names, aliases, code). 0 means no match: every query word must match.
func Score(query string, names ...string) float64 {
	qt := Normalize(query)
	if len(qt) == 0 {
		return 0
	}
	best := 0.0
	for _, name := range names {
		ct := Normalize(name)
		if len(ct) == 0 {
			continue
		}
		// Words often typed together: "redlabel", "parleg", "surfexcel".
		n0 := len(ct)
		for i := 0; i+1 < n0 && i < 6; i++ {
			if !isNumber(ct[i]) && !isNumber(ct[i+1]) {
				ct = append(ct, ct[i]+ct[i+1])
			}
		}
		total := 0.0
		ok := true
		for _, q := range qt {
			tb := 0.0
			for _, c := range ct {
				if s := tokenScore(q, c); s > tb {
					tb = s
				}
			}
			if tb == 0 {
				ok = false
				break
			}
			total += tb
		}
		if !ok {
			continue
		}
		s := total / float64(len(qt))
		if tokenScore(qt[0], ct[0]) >= 2 {
			s += 0.5 // query starts like the name
		}
		s -= 0.01 * float64(len(ct)-len(qt)) // prefer tighter matches
		if s > best {
			best = s
		}
	}
	return best
}

// Doc is something to search: an id and all names it goes by.
type Doc struct {
	ID    string
	Names []string
}

// Rank returns the ids of matching docs, best first.
func Rank(query string, docs []Doc, limit int) []string {
	type hit struct {
		id    string
		score float64
		order int
	}
	var hits []hit
	for i, d := range docs {
		if s := Score(query, d.Names...); s > 0 {
			hits = append(hits, hit{d.ID, s, i})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.id
	}
	return out
}
