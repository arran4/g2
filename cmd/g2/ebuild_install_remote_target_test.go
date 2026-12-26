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
	installFixtureFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Remote Test\n\temail = remote@example.org\n")
}

func TestInstallRemoteTarget(t *testing.T) {
	checkout, bare := gitInstallCheckout(t)
	installRemoteTestIdentity(t)
	before := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
	candidate := filepath.Join(t.TempDir(), "demo-1.0.ebuild")
	installFixtureFile(t, candidate, transferEbuild)
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	args := []string{"--from", candidate, "--to", "git:" + bare, "--atom", "app-misc/demo", "--mode", "push", "--cache-mode", "none"}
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
}

func TestInstallRemoteTargetAdvance(t *testing.T) {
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
			gitOpts := installGitOptions{mode: "push", remote: "origin"}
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
