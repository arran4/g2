package main

import (
	"reflect"
	"testing"
)

func TestLazyWorldRankOriginalIndices(t *testing.T) {
	lines := []string{"cat-portage/other", "sys-apps/portage", "sys-apps/portage-utils", "# Portage notes", "=sys-apps/portage-3.0", "sys-apps/portage"}
	original := append([]string(nil), lines...)
	for _, tc := range []struct {
		query string
		want  []int
	}{
		{"", []int{0, 1, 2, 3, 4, 5}},
		{"portage", []int{1, 4, 5, 2, 0, 3}},
		{"cat-portage", []int{0}},
		{"notes", []int{3}},
	} {
		if got := worldRankIndices(lines, tc.query); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%q: got %v want %v", tc.query, got, tc.want)
		}
	}
	if !reflect.DeepEqual(lines, original) {
		t.Fatal("display reordered source")
	}
}
