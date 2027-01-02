package main

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Package names are primary. The category is a separate field: an exact
// category query intentionally selects that category, but a partial category
// match cannot outrank a name or even a description match.
type lazyCandidate struct{ atom, description string }
type lazyScore struct{ class, total, distance int }

func lazyWords(s string) []string {
	runes := []rune(s)
	var words []string
	start := -1
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			if start >= 0 {
				words = append(words, string(runes[start:i]))
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
			continue
		}
		p := runes[i-1]
		if unicode.IsUpper(r) && (unicode.IsLower(p) || unicode.IsDigit(p) || (unicode.IsUpper(p) && i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
			words = append(words, string(runes[start:i]))
			start = i
		}
	}
	if start >= 0 {
		words = append(words, string(runes[start:]))
	}
	return words
}
func lazyAcronym(query string, words []string) bool {
	if len(words) < 2 {
		return false
	}
	letters := 0
	for _, r := range query {
		if unicode.IsUpper(r) {
			letters++
		} else if !unicode.IsDigit(r) {
			return false
		}
	}
	if letters < 2 {
		return false
	}
	var b strings.Builder
	for _, word := range words {
		r, _ := utf8.DecodeRuneInString(word)
		b.WriteRune(unicode.ToUpper(r))
	}
	return strings.EqualFold(b.String(), query)
}
func lazySubsequence(name, term string) (int, bool) {
	h, n := []rune(name), []rune(term)
	if len(n) == 0 {
		return 0, true
	}
	best := len(h) + 1
	for i, r := range h {
		if r != n[0] {
			continue
		}
		j, end := 1, i+1
		for ; end < len(h) && j < len(n); end++ {
			if h[end] == n[j] {
				j++
			}
		}
		if j == len(n) {
			best = min(best, end-i-len(n))
		}
	}
	return best, best <= len(h)
}
func lazyNameScore(name, query string) (lazyScore, bool) {
	if strings.EqualFold(name, query) {
		return lazyScore{}, true
	}
	words := lazyWords(name)
	qwords := lazyWords(query)
	normalized := strings.ToLower(strings.Join(words, " "))
	normalizedQuery := strings.ToLower(strings.Join(qwords, " "))
	if normalizedQuery != "" && normalized == normalizedQuery {
		return lazyScore{class: 2}, true
	}
	if lazyAcronym(query, words) {
		return lazyScore{class: 3}, true
	}
	name = strings.ToLower(name)
	for i := range words {
		words[i] = strings.ToLower(words[i])
	}
	var score lazyScore
	for _, term := range strings.Fields(strings.ToLower(query)) {
		class, distance := 0, 0
		switch {
		case strings.HasPrefix(name, term):
			class = 4
			if len(words) > 0 && words[0] != term {
				distance = 1
			}
		default:
			for i, w := range words {
				if w == term {
					class, distance = 5, i
					break
				}
			}
			if class == 0 {
				for i, w := range words {
					if strings.HasPrefix(w, term) {
						class, distance = 6, i
						break
					}
				}
			}
			if class == 0 {
				if i := strings.Index(name, term); i >= 0 {
					class, distance = 7, i
				} else if d, ok := lazySubsequence(name, term); ok {
					class, distance = 8, d
				} else {
					return lazyScore{}, false
				}
			}
		}
		score.class = max(score.class, class)
		score.total += class
		score.distance += distance
	}
	return score, true
}
func lazyCandidateScore(p lazyCandidate, query string) (lazyScore, bool) {
	category, name, has := strings.Cut(p.atom, "/")
	if !has {
		name = category
		category = ""
	}
	if strings.EqualFold(p.atom, query) || strings.EqualFold(name, query) {
		return lazyScore{}, true
	}
	if category != "" && strings.EqualFold(category, query) {
		return lazyScore{class: 1}, true
	}
	if cat, part, ok := strings.Cut(query, "/"); ok && part != "" && strings.EqualFold(cat, category) {
		if s, found := lazyNameScore(name, part); found {
			return s, true
		}
	}
	if s, ok := lazyNameScore(name, query); ok {
		return s, true
	}
	all := func(h string) bool {
		for _, term := range strings.Fields(strings.ToLower(query)) {
			if !strings.Contains(strings.ToLower(h), term) {
				return false
			}
		}
		return true
	}
	if all(p.description) {
		return lazyScore{class: 9}, true
	}
	if category != "" && (all(category) || all(p.atom)) {
		return lazyScore{class: 10}, true
	}
	return lazyScore{}, false
}
func lazyRank(candidates []lazyCandidate, query string) []lazyCandidate {
	query = strings.TrimSpace(query)
	if query == "" {
		return slices.Clone(candidates)
	}
	type ranked struct {
		p lazyCandidate
		s lazyScore
	}
	var result []ranked
	for _, p := range candidates {
		if s, ok := lazyCandidateScore(p, query); ok {
			result = append(result, ranked{p, s})
		}
	}
	slices.SortStableFunc(result, func(a, b ranked) int {
		if n := cmp.Compare(a.s.class, b.s.class); n != 0 {
			return n
		}
		if n := cmp.Compare(a.s.total, b.s.total); n != 0 {
			return n
		}
		if n := cmp.Compare(a.s.distance, b.s.distance); n != 0 {
			return n
		}
		_, an, _ := strings.Cut(a.p.atom, "/")
		_, bn, _ := strings.Cut(b.p.atom, "/")
		if an == "" {
			an = a.p.atom
		}
		if bn == "" {
			bn = b.p.atom
		}
		if n := cmp.Compare(utf8.RuneCountInString(an), utf8.RuneCountInString(bn)); n != 0 {
			return n
		}
		return strings.Compare(a.p.atom, b.p.atom)
	})
	out := make([]lazyCandidate, len(result))
	for i, p := range result {
		out[i] = p.p
	}
	return out
}
