package g2

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/txtar"
)

type fixturePortageQuery func(repo, category, pkg, pvr string, keys []string) (map[string]string, error)

func (q fixturePortageQuery) QueryMetadata(repo, category, pkg, pvr string, keys []string) (map[string]string, error) {
	return q(repo, category, pkg, pvr, keys)
}

func TestAuthoritativePortageCacheTXTAR(t *testing.T) {
	fixtures, err := fs.Glob(cacheTestdataFS, "testdata/cache/native_*.txtar")
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("fixtures: %v, %v", fixtures, err)
	}
	for _, file := range fixtures {
		t.Run(path.Base(file), func(t *testing.T) {
			raw, err := cacheTestdataFS.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			input, expected := SplitInputExpected(txtar.Parse(raw))
			mode := strings.TrimSpace(string(input["fixture"].Data))
			const target = "metadata/md5-cache/app-misc/pkg-1-r2"
			const unrelated = "metadata/md5-cache/app-misc/unrelated-9"
			mem := NewMemCacheFS(input)
			policy := NewCachePolicy(CacheModeCI)
			policy.RequirePortageMetadata = true
			queries := 0
			if mode != "none" {
				policy.PortageContext = fixturePortageQuery(func(repo, cat, pkg, pvr string, keys []string) (map[string]string, error) {
					queries++
					if repo != "fixture" || cat != "app-misc" || pkg != "pkg" || pvr != "1-r2" {
						t.Fatalf("wrong exact query: %s/%s-%s::%s", cat, pkg, pvr, repo)
					}
					if !slices.Contains(keys, "DEFINED_PHASES") {
						t.Fatal("missing phase query")
					}
					switch mode {
					case "unavailable":
						return nil, ErrPortageUnavailable
					case "failure":
						return nil, errors.New("fixture native failure")
					}
					values := map[string]string{}
					for _, key := range keys {
						values[key] = ""
					}
					if mode == "incomplete" {
						delete(values, "DEFINED_PHASES")
						return values, nil
					}
					for _, l := range strings.Split(string(input["response"].Data), "\n") {
						if k, v, ok := strings.Cut(l, "="); ok {
							values[k] = v
						}
					}
					return values, nil
				})
			}
			err = GenerateCacheFS(mem, ".", []string{"app-misc/pkg"}, policy)
			if want := input["error"]; want != nil {
				if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(string(want.Data))) {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(mem.Creates)+len(mem.Removes)+len(mem.RemoveAlls) != 0 {
					t.Fatal("cache mutated after evaluation error")
				}
				if got, _ := fs.ReadFile(mem, target); string(got) != "old=preserved\n" {
					t.Fatalf("replaced stale cache on failure: %q", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for name, f := range expected {
				got, err := fs.ReadFile(mem, name)
				if err != nil || string(got) != string(f.Data) {
					t.Error(fmt.Sprintf("%s: %v\ngot:\n%s\nwant:\n%s", name, err, got, f.Data))
				}
			}
			if got, _ := fs.ReadFile(mem, unrelated); string(got) != "other=preserved\n" {
				t.Fatalf("mutated unrelated entry: %q", got)
			}
			writes := len(mem.Creates)
			if err := GenerateCacheFS(mem, ".", []string{"app-misc/pkg"}, policy); err != nil {
				t.Fatal(err)
			}
			if queries != 2 || len(mem.Creates) != writes {
				t.Fatalf("replay: queries=%d writes=%d (previous %d)", queries, len(mem.Creates), writes)
			}
		})
	}
}

func TestStagedPortageExcludesCommittedCacheTXTAR(t *testing.T) {
	raw, err := cacheTestdataFS.ReadFile("testdata/cache/staged_native_install.txtar")
	if err != nil {
		t.Fatal(err)
	}
	input, _ := SplitInputExpected(txtar.Parse(raw))
	repo, bin := t.TempDir(), t.TempDir()
	for name, f := range input {
		if !strings.HasPrefix(name, "metadata/") {
			continue
		}
		disk := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(disk), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(disk, f.Data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "portageq"), input["portageq"].Data, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := stagedPortageContext{
		repoDir: repo, repoName: "fixture", category: "app-misc", pkgName: "pkg",
		ebuildName: "pkg-1-r2.ebuild", ebuildBytes: input["candidate"].Data,
		policy: &CachePolicy{Mode: CacheModeStrict, RequirePortageMetadata: true},
	}
	got, err := ctx.QueryMetadata("fixture", "app-misc", "pkg", "1-r2", []string{"DEFINED_PHASES"})
	if err != nil || got["DEFINED_PHASES"] != "install" {
		t.Fatalf("isolated Portage query: %v, %v", got, err)
	}
	for _, k := range []string{"md5-cache", "md5-dict", "cache", "pms"} {
		if _, err := os.Stat(filepath.Join(repo, "metadata", k, "app-misc", "pkg-1-r2")); err != nil {
			t.Fatal(err)
		}
	}
}
