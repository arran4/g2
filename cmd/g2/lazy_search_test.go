package main

import (
	"reflect"
	"testing"
)

func TestLazyRankCategoryPriority(t *testing.T) {
	in := []lazyCandidate{{"dev-python/requests", "HTTP library"}, {"app-misc/python-tools", "helpers"}, {"app-misc/pytool", "Python tool"}, {"dev-python/other", "other"}, {"app-misc/python", "exact"}, {"dev-lang/python", "interpreter"}}
	names := func(q string) []string {
		var out []string
		for _, p := range lazyRank(in, q) {
			out = append(out, p.atom)
		}
		return out
	}
	if got := names("python"); !reflect.DeepEqual(got, []string{"app-misc/python", "dev-lang/python", "app-misc/python-tools", "app-misc/pytool", "dev-python/other", "dev-python/requests"}) {
		t.Fatalf("partial category outranked package or description: %v", got)
	}
	if got := names("dev-python"); !reflect.DeepEqual(got, []string{"dev-python/other", "dev-python/requests"}) {
		t.Fatalf("exact category: %v", got)
	}
	if got := names("dev-lang/python"); !reflect.DeepEqual(got, []string{"dev-lang/python"}) {
		t.Fatalf("exact atom: %v", got)
	}
	if got := names("unfindable"); len(got) != 0 {
		t.Fatal(got)
	}
}
