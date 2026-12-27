package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arran4/g2"
)

func installRemoteTestIdentity(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	installFixtureFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Remote Test\n\temail = remote@example.org\n")
}

func TestInstallRemoteTarget(t *testing.T) {
	for _, selector := range []string{"git:", "git-cli:"} {
		t.Run(selector, func(t *testing.T) {
			checkout, bare := gitInstallCheckout(t)
			installRemoteTestIdentity(t)
			before := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
			candidate := filepath.Join(t.TempDir(), "demo-1.0.ebuild")
			installFixtureFile(t, candidate, transferEbuild)
			cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
			args := []string{"--from", candidate, "--to", selector + bare, "--atom", "app-misc/demo", "--mode", "push", "--cache-mode", "none"}
			if err := cfg.cmdEbuildInstall(append([]string{"--dry-run"}, args...)); err != nil {
				t.Fatal(err)
			}
			if remote := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk"); remote != before {
				t.Fatal("dry run published")
			}
			if err := cfg.cmdEbuildInstall(args); err != nil {
				t.Fatal(err)
			}
			after := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
			if after == before {
				t.Fatal("install not published")
			}
			if got := gitInstallTest(t, bare, "diff", "--name-only", before, after); got != "app-misc/demo/demo-1.0.ebuild" {
				t.Fatalf("unexpected changed files %s", got)
			}
			if local := gitInstallTest(t, checkout, "rev-parse", "HEAD"); local != before {
				t.Fatal("changed user's independent checkout")
			}
			if err := cfg.cmdEbuildInstall(args); err != nil {
				t.Fatal(err)
			}
			if remote := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk"); remote != after {
				t.Fatal("no-op pushed")
			}
		})
	}
}

func TestInstallRemoteTargetAdvance(t *testing.T) {
	for _, backend := range []string{"go-git", "git"} {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name, concurrentFile string
				pinned               bool
				wantSuccess          bool
			}{
				{"unrelated", "README", false, true},
				{"similar-package", "metadata/md5-cache/app-misc/demo-addons-1.0", false, true},
				{"same-package-new-version", "app-misc/demo/demo-2.0.ebuild", false, false},
				{"same-package-cache", "metadata/md5-cache/app-misc/demo-2.0", false, false},
				{"pinned", "README", true, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					checkout, bare := gitInstallCheckout(t)
					installRemoteTestIdentity(t)
					before := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
					var concurrent string
					attempts := 0
					opts := g2.InstallEbuildOptions{
						Atom: "app-misc/demo", CandidateFilename: "demo-1.0.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone,
						BeforeApply: func(category, pkg string, plan []g2.PlannedMutation) error {
							attempts++
							if attempts == 1 {
								installFixtureFile(t, filepath.Join(checkout, tc.concurrentFile), "concurrent edit")
								gitInstallTest(t, checkout, "add", tc.concurrentFile)
								gitInstallTest(t, checkout, "commit", "-m", "other writer")
								gitInstallTest(t, checkout, "push", "origin", "trunk")
								concurrent = gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
							}
							return nil
						},
					}
					gitOpts := installGitOptions{mode: "push", remote: "origin", backend: backend, nativeRemote: backend == "git"}
					if tc.pinned {
						gitOpts.expectedBase = before
					}
					res, state, err := installRemoteDestination(bare, opts, gitOpts)
					remote := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
					if tc.wantSuccess {
						if err != nil || attempts != 2 || state.State != "pushed" || remote == concurrent {
							t.Fatalf("replan failed: attempts %d result %+v git %+v error %v", attempts, res, state, err)
						}
						if parent := gitInstallTest(t, bare, "rev-parse", remote+"^"); parent != concurrent {
							t.Fatal("replan not based on current remote")
						}
						if !strings.Contains(res.TargetEbuildPath, "#refs/heads/trunk:app-misc/demo/") {
							t.Fatalf("returned stale temp path %s", res.TargetEbuildPath)
						}
					} else if err == nil || remote != concurrent || attempts != 1 {
						t.Fatalf("unexpected publication: attempts %d remote %s concurrent %s error %v", attempts, remote, concurrent, err)
					}
					if _, err := os.Stat(filepath.Join(checkout, "app-misc/demo/demo-1.0.ebuild")); !os.IsNotExist(err) {
						t.Fatal("unrelated local checkout was changed")
					}
				})
			}
		})
	}
}

func TestInstallRemoteTargetRejectsSameEndpoint(t *testing.T) {
	_, bare := gitInstallCheckout(t)
	alias := filepath.Join(t.TempDir(), "alias.git")
	if err := os.Symlink(bare, alias); err != nil {
		t.Fatal(err)
	}
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	err := cfg.cmdEbuildInstall([]string{"--from", "git:" + bare, "--to", "git:" + alias, "--mode", "push", "app-misc/demo"})
	if err == nil || !strings.Contains(err.Error(), "must differ") {
		t.Fatalf("expected same repository error, got %v", err)
	}
	if !sameInstallGitLocation("https://example.org/org/overlay.git", "git@example.org:org/overlay") ||
		sameInstallGitLocation("ssh://git@example.org:2222/org/overlay.git", "https://example.org/org/overlay.git") {
		t.Fatal("incorrect hosted repository identity")
	}
}

func TestNativeRemoteRejectsRewindAndDeletion(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		for _, action := range []string{"rewind", "delete"} {
			name := action
			if pinned {
				name += "-pinned"
			}
			t.Run(name, func(t *testing.T) {
				checkout, bare := gitInstallCheckout(t)
				installRemoteTestIdentity(t)
				older := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
				installFixtureFile(t, filepath.Join(checkout, "README"), "new base")
				gitInstallTest(t, checkout, "commit", "-am", "advance base")
				gitInstallTest(t, checkout, "push", "origin", "trunk")
				before := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
				attempts := 0
				opts := g2.InstallEbuildOptions{
					Atom: "app-misc/demo", CandidateFilename: "demo-1.0.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone,
					BeforeApply: func(string, string, []g2.PlannedMutation) error {
						attempts++
						if attempts != 1 {
							t.Fatal("unexpected replan")
						}
						if action == "rewind" {
							gitInstallTest(t, bare, "update-ref", "refs/heads/trunk", older, before)
						} else {
							gitInstallTest(t, bare, "update-ref", "-d", "refs/heads/trunk", before)
						}
						return nil
					},
				}
				gitOpts := installGitOptions{mode: "push", remote: "origin", backend: "git", nativeRemote: true}
				if pinned {
					gitOpts.expectedBase = before
				}
				_, _, err := installRemoteDestination(bare, opts, gitOpts)
				if err == nil {
					t.Fatal("native push accepted changed or deleted branch")
				}
				refs := gitInstallTest(t, bare, "for-each-ref", "--format=%(objectname)", "refs/heads/trunk")
				if (action == "rewind" && refs != older) || (action == "delete" && refs != "") {
					t.Fatalf("unexpected destination ref %q", refs)
				}
			})
		}
	}
}

func TestNativeRemoteSourceAndTargetIndependent(t *testing.T) {
	source, sourceBare := gitInstallCheckout(t)
	var targetBare string
	installRemoteTestIdentity(t)
	installFixtureFile(t, filepath.Join(source, "app-misc/demo/demo-1.0.ebuild"), transferEbuild)
	gitInstallTest(t, source, "add", "app-misc")
	gitInstallTest(t, source, "commit", "-m", "candidate")
	gitInstallTest(t, source, "push", "origin", "trunk")
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	for _, pair := range [][2]string{{"git-cli:", "git:"}, {"git:", "git-cli:"}, {"git-cli:", "git-cli:"}} {
		_, targetBare = gitInstallCheckout(t)
		args := []string{"--from", pair[0] + sourceBare, "--to", pair[1] + targetBare, "--mode", "push", "--cache-mode", "none", "app-misc/demo"}
		if err := cfg.cmdEbuildInstall(args); err != nil {
			t.Fatal(err)
		}
		if got := gitInstallTest(t, targetBare, "show", "refs/heads/trunk:app-misc/demo/demo-1.0.ebuild"); got != strings.TrimSpace(transferEbuild) {
			t.Fatalf("wrong candidate: %q", got)
		}
	}
	for _, flags := range [][]string{{"--mode", "apply"}, {"--mode", "push", "--to-token-env", "ANY_VAR"}, {"--mode", "push", "--git-backend", "go-git"}, {"--mode", "pr", "--to-token-user", "user"}} {
		args := append([]string{"--from", "git-cli:" + sourceBare, "--to", "git-cli:" + targetBare}, flags...)
		args = append(args, "app-misc/demo")
		if err := cfg.cmdEbuildInstall(args); err == nil || !strings.Contains(err.Error(), "git-cli:") {
			t.Fatalf("expected native destination selection error, got %v", err)
		}
	}
}

func TestNativePushRejectsNonChild(t *testing.T) {
	checkout, bare := gitInstallCheckout(t)
	installRemoteTestIdentity(t)
	old := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	installFixtureFile(t, filepath.Join(checkout, "README"), "remote head")
	gitInstallTest(t, checkout, "commit", "-am", "main advancement")
	gitInstallTest(t, checkout, "push", "origin", "trunk")
	base := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	gitInstallTest(t, checkout, "checkout", "-b", "sibling", old)
	installFixtureFile(t, filepath.Join(checkout, "README"), "sibling head")
	gitInstallTest(t, checkout, "commit", "-am", "sibling commit")
	gitInstallTest(t, checkout, "push", "origin", "sibling")
	sibling := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	cloned, err := cloneNativeInstallTarget(bare, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cloned.close()
	ref, sha, err := cloned.native.RemoteBase("origin", "")
	if err != nil || sha != base {
		t.Fatalf("unexpected base %s: %v", sha, err)
	}
	if err := cloned.native.Push("origin", ref, base, sibling); err == nil {
		t.Fatal("native lease must refuse a non-child even at exact remote base")
	}
	if got := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk"); got != base {
		t.Fatal("remote history rewritten")
	}
}

func TestNativeRemoteLiteralStagingPaths(t *testing.T) {
	_, bare := gitInstallCheckout(t)
	installRemoteTestIdentity(t)
	// Inherited caller glob settings must not expand package file paths.
	t.Setenv("GIT_GLOB_PATHSPECS", "1")
	cloned, err := cloneNativeInstallTarget(bare, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cloned.close()
	file := "literal[1].conf"
	installFixtureFile(t, filepath.Join(cloned.root, file), "target")
	installFixtureFile(t, filepath.Join(cloned.root, "literal1.conf"), "unrelated")
	if err := cloned.native.Stage([]string{file}); err != nil {
		t.Fatal(err)
	}
	status, err := cloned.native.Status()
	if err != nil || !status[file].staged || status["literal1.conf"].staged {
		t.Fatalf("unexpected native status %v: %v", status, err)
	}
}
