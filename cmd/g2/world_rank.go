package main

import (
	"cmp"
	"slices"
	"strings"

	"github.com/arran4/g2"
)

// Only the filtered display order changes; every result retains its original
// file index, including duplicate atoms and comment lines.
func worldRankIndices(lines []string, query string) []int {
	query = strings.TrimSpace(query)
	if query == "" {
		result := make([]int, len(lines))
		for i := range result {
			result[i] = i
		}
		return result
	}
	type match struct {
		index int
		score lazyScore
	}
	result := []match{}
	for i, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))
		raw, _, _ := strings.Cut(trimmed, "#")
		raw = strings.TrimSpace(raw)
		atom := g2.ParsePackageAtom(raw)
		var score lazyScore
		found := false
		if strings.EqualFold(raw, query) {
			found = true
			score = lazyScore{}
		}
		if !found && atom.Category != "" && lazyBareAtom.MatchString(atom.Category+"/"+atom.Name) {
			score, found = lazyCandidateScore(lazyCandidate{atom: atom.Category + "/" + atom.Name}, query)
		}
		if !found && strings.Contains(strings.ToLower(line), strings.ToLower(query)) {
			score, found = lazyScore{class: 11}, true
		}
		if found {
			result = append(result, match{i, score})
		}
	}
	slices.SortStableFunc(result, func(a, b match) int {
		if v := cmp.Compare(a.score.class, b.score.class); v != 0 {
			return v
		}
		if v := cmp.Compare(a.score.total, b.score.total); v != 0 {
			return v
		}
		return cmp.Compare(a.score.distance, b.score.distance)
	})
	out := make([]int, len(result))
	for i, v := range result {
		out[i] = v.index
	}
	return out
}
