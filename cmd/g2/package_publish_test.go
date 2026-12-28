package main

import (
	"bytes"
	"golang.org/x/tools/txtar"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPreparedPublication(t *testing.T) {
	if os.Getenv("G2_TEST_PREPARED_PUBLICATION") != "1" {
		t.Skip("native Git integration; opt in with G2_TEST_PREPARED_PUBLICATION=1")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	const recipe = "app-admin/test-bin/test-bin-1.0.ebuild"
	const replacement = "app-admin/test-bin/test-bin-2.0.ebuild"
	const cache = "metadata/md5-cache/app-admin/test-bin-1.0"
	const replacementCache = "metadata/md5-cache/app-admin/test-bin-2.0"
	const sibling = "metadata/md5-cache/app-admin/test-bin-1bar-1.0"
	const absentCache = "metadata/cache/app-admin/test-bin-1.0"
	for _, backend := range []string{"git", "go-git"} {
		for _, scenario := range []string{"owned deletion", "up-to-date", "pre-staged outside", "unstaged outside", "retained cache deletion", "remote independent", "remote independent strict", "remote owned", "remote cache addition", "rejected push", "remote branch deleted", "wrong branch", "wrong base", "remote rewind"} {
			t.Run(backend+"/"+scenario, func(t *testing.T) {
				root := t.TempDir()
				bare := filepath.Join(root, "remote.git")
				work := filepath.Join(root, "work")
				competitor := filepath.Join(root, "competitor")
				run := func(dir string, args ...string) string { return gitInstallTest(t, dir, args...) }
				put := func(dir, name, value string) { t.Helper(); installFixtureFile(t, filepath.Join(dir, name), value) }
				remove := func(name string) {
					t.Helper()
					if e := os.Remove(filepath.Join(work, name)); e != nil {
						t.Fatal(e)
					}
				}
				configure := func(dir string) {
					run(dir, "config", "user.name", "Fixture")
					run(dir, "config", "user.email", "fixture@example.invalid")
				}
				run(root, "init", "--bare", "--initial-branch=main", bare)
				run(root, "clone", bare, work)
				configure(work)
				put(work, recipe, "old recipe\n")
				put(work, cache, "old cache\n")
				put(work, sibling, "sibling cache\n")
				put(work, "outside", "original\n")
				run(work, "add", ".")
				run(work, "commit", "-m", "initial")
				run(work, "push", "origin", "HEAD:refs/heads/main")
				initial := run(work, "rev-parse", "HEAD")
				run(work, "commit", "--allow-empty", "-m", "second")
				run(work, "push", "origin", "HEAD:refs/heads/main")
				base := run(work, "rev-parse", "HEAD")
				run(root, "clone", bare, competitor)
				configure(competitor)
				if scenario == "retained cache deletion" {
					remove(cache)
				} else if scenario != "up-to-date" {
					remove(recipe)
					remove(cache)
					put(work, replacement, "new recipe\n")
					put(work, replacementCache, "new cache\n")
				}
				var branch = "main"
				expected := base
				retry := false
				switch scenario {
				case "pre-staged outside":
					put(work, "outside", "outside mutation\n")
					run(work, "add", "outside")
				case "unstaged outside":
					put(work, "outside", "outside mutation\n")
				case "remote independent", "remote independent strict", "remote owned", "remote cache addition":
					p := "outside"
					if scenario == "remote owned" {
						p = recipe
					}
					if scenario == "remote cache addition" {
						p = absentCache
					}
					put(competitor, p, "remote mutation\n")
					run(competitor, "add", p)
					run(competitor, "commit", "-m", "competitor")
					run(competitor, "push", "origin", "HEAD:refs/heads/main")
					retry = scenario != "remote independent strict"
				case "rejected push":
					if e := os.WriteFile(filepath.Join(bare, "hooks", "pre-receive"), []byte("#!/bin/sh\nexit 1\n"), 0755); e != nil {
						t.Fatal(e)
					}
				case "remote branch deleted":
					run(bare, "update-ref", "-d", "refs/heads/main")
					retry = true
				case "remote rewind":
					run(bare, "update-ref", "refs/heads/main", initial)
					retry = true
				case "wrong branch":
					branch = "other"
				case "wrong base":
					expected = initial
				}
				before := run(bare, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
				statusBefore := run(work, "status", "--porcelain=v1", "--untracked-files=all", "--no-renames")
				opts := installGitOptions{mode: "push", backend: backend, nativeRemote: backend == "git", remote: "origin", base: branch, expectedBase: expected, prepared: true, allowRemoteAdvance: retry}
				res, e := publishPreparedPackage(work, "app-admin/test-bin", opts)
				switch scenario {
				case "owned deletion", "remote independent":
					if e != nil {
						t.Fatal(e)
					}
					want := []string{recipe, replacement, cache, replacementCache}
					if !reflect.DeepEqual(res.Paths, want) {
						t.Fatalf("plan = %q, want %q", res.Paths, want)
					}
					wantTree := strings.Join([]string{replacement, sibling, replacementCache, "outside"}, "\n")
					if got := run(bare, "ls-tree", "-r", "--name-only", "main"); got != wantTree {
						t.Fatalf("tree = %q, want %q", got, wantTree)
					}
					for p, v := range map[string]string{replacement: "new recipe", replacementCache: "new cache", sibling: "sibling cache"} {
						if got := run(bare, "show", "main:"+p); got != v {
							t.Fatalf("%s = %q, want %q", p, got, v)
						}
					}
					fixture, err := txtar.ParseFile("testdata/prepared-publication/published.txtar")
					if err != nil {
						t.Fatal(err)
					}
					actual := &txtar.Archive{}
					actual.Files = append(actual.Files, txtar.File{Name: "planned-paths", Data: []byte(strings.Join(res.Paths, "\n") + "\n")})
					for _, name := range []string{replacement, sibling, replacementCache} {
						cmd := exec.Command("git", "show", "main:"+name)
						cmd.Dir = bare
						cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
						data, err := cmd.Output()
						if err != nil {
							t.Fatal(err)
						}
						actual.Files = append(actual.Files, txtar.File{Name: name, Data: data})
					}
					if !bytes.Equal(txtar.Format(actual), txtar.Format(fixture)) {
						t.Fatalf("publication fixture mismatch:\n%s\nwant:\n%s", txtar.Format(actual), txtar.Format(fixture))
					}
					if got := run(bare, "rev-list", "--parents", "-n", "1", "main"); got != res.Commit+" "+strings.Fields(before)[1] {
						t.Fatalf("publication is not exact direct parent: %s", got)
					}
					if scenario == "remote independent" {
						if got := run(bare, "show", "main:outside"); got != "remote mutation" {
							t.Fatal(got)
						}
						if run(work, "status", "--porcelain=v1", "--untracked-files=all", "--no-renames") != statusBefore || run(work, "rev-parse", "HEAD") != base {
							t.Fatal("replay modified original checkout")
						}
					}
				case "up-to-date":
					if e != nil || res.State != "unchanged" {
						t.Fatal(res, e)
					}
					if got := run(bare, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"); got != before {
						t.Fatal("no-op changed remote")
					}
				default:
					if e == nil {
						t.Fatalf("unsafe success: %+v", res)
					}
					if got := run(bare, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"); got != before {
						t.Fatalf("remote changed: %q != %q", got, before)
					}
					if scenario != "rejected push" {
						if run(work, "status", "--porcelain=v1", "--untracked-files=all", "--no-renames") != statusBefore || run(work, "rev-parse", "HEAD") != base {
							t.Fatal("rejection modified original work/index")
						}
					} else if run(work, "show", "HEAD:"+replacement) != "new recipe" {
						t.Fatal("local commit lost")
					}
				}
			})
		}
	}
}
