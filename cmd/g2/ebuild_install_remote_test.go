package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallRemoteSourcePinned(t *testing.T) {
	checkout, bare := gitInstallCheckout(t)
	packageDir := filepath.Join(checkout, "app-misc", "demo")
	installFixtureFile(t, filepath.Join(packageDir, "demo-1.0.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(packageDir, "files", "sample.conf"), "v1")
	gitInstallTest(t, checkout, "add", "app-misc")
	gitInstallTest(t, checkout, "commit", "-m", "first recipe")
	first := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	gitInstallTest(t, checkout, "tag", "-am", "first release", "v1")
	gitInstallTest(t, checkout, "branch", "v1")
	installFixtureFile(t, filepath.Join(packageDir, "demo-2.0.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(packageDir, "files", "sample.conf"), "v2")
	gitInstallTest(t, checkout, "add", "app-misc")
	gitInstallTest(t, checkout, "commit", "-m", "second recipe")
	gitInstallTest(t, checkout, "push", "origin", "--all")
	gitInstallTest(t, checkout, "push", "origin", "--tags")
	second := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	for _, fixture := range []struct{ ref, want, version, attachment string }{
		{"", second, "2.0", "v2"}, {"refs/tags/v1", first, "1.0", "v1"},
		{first, first, "1.0", "v1"}, {"refs/heads/v1", first, "1.0", "v1"},
	} {
		t.Run(fixture.ref, func(t *testing.T) {
			root, snapshot, cleanup, err := checkoutInstallSource(bare, fixture.ref)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(cleanup)
			if snapshot.Commit != fixture.want {
				t.Fatalf("resolved %v; wanted %s", snapshot, fixture.want)
			}
			cleanup()
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatal("temporary checkout not removed")
			}
			dest := t.TempDir()
			cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
			args := []string{"--from", "git:" + bare, "--to", dest, "--cache-mode", "none", "--from-ref", fixture.ref, "app-misc/demo"}
			if err := cfg.cmdEbuildInstall(args); err != nil {
				t.Fatal(err)
			}
			installed := filepath.Join(dest, "app-misc", "demo")
			if _, err := os.Stat(filepath.Join(installed, "demo-"+fixture.version+".ebuild")); err != nil {
				t.Fatal(err)
			}
			a, err := os.ReadFile(filepath.Join(installed, "files", "sample.conf"))
			if err != nil || string(a) != fixture.attachment {
				t.Fatalf("attachment %q, error %v", a, err)
			}
		})
	}
	for _, ref := range []string{"v1", "missing", "trunk~1"} {
		_, _, cleanup, err := checkoutInstallSource(bare, ref)
		if err == nil {
			cleanup()
			t.Fatalf("unexpectedly accepted %q", ref)
		}
	}
}

func TestInstallRemoteURL(t *testing.T) {
	for _, input := range []string{"git:https://git.example.org/org/overlay.git", "ssh://git@git.example.org/org/overlay.git", "git@git.example.org:org/overlay.git", "git:./repository.git"} {
		if _, remote, err := installGitURL(input); !remote || err != nil {
			t.Fatalf("rejected %q: %v", input, err)
		}
	}
	for _, input := range []string{"https://secret@git.example.org/repo", "ssh://user:secret@git.example.org/repo", "http://git.example.org/repo", "https://git.example.org/org/overlay/raw/main/app-misc/demo/demo-1.ebuild", "git:relative-without-selector"} {
		if _, _, err := installGitURL(input); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe or credential-bearing error for %q: %v", input, err)
		}
	}
}
